// A stand-in for the Claude Code CLI, speaking the stream-json protocol the daemon drives it with.
//
// It does what a real agent does when asked to keep an eye on something: it starts a command in the
// background, says so, and ends its turn while the command keeps running and writing output. The tests use
// that to show the laptop app's Activity panel what it shows with the real thing.
//
//   [background:<description>]  starts a background command that prints a line every 250 ms
//   [finish]                    ends every background command as completed
//   [subagent]                  reports a subagent at work
//   [schedule:<prompt>]         schedules itself a prompt every ten minutes (CronCreate)
//   [unschedule]                removes its schedules again (CronDelete)
//   [folder]                    says which folder it keeps its login in (a Claude account's, CLAUDE_CONFIG_DIR)
//
// `claude auth status` and `claude auth login` work on the folder too: login shows a page to open, asks for the
// code, and keeps the code as who signed in ("who" in the folder); status says who that is.
//
// Started by a wrapper the test harness writes (see daemon-harness.ts, option `fakeClaude`).
import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';

if (process.argv.includes('--version')) {
  console.log('2.1.334 (Claude Code)');
  process.exit(0);
}

const folder = process.env.CLAUDE_CONFIG_DIR || path.join(process.env.HOME || '', '.claude');
const whoFile = path.join(folder, 'who');
if (process.argv[2] === 'auth' && process.argv[3] === 'status') {
  const who = fs.existsSync(whoFile) ? fs.readFileSync(whoFile, 'utf8').trim() : '';
  console.log(JSON.stringify(who ? { loggedIn: true, authMethod: 'claude.ai', email: who, subscriptionType: 'max' } : { loggedIn: false, authMethod: 'none' }));
  process.exit(who ? 0 : 1);
}
if (process.argv[2] === 'auth' && process.argv[3] === 'login') {
  console.log('Opening browser to sign in…');
  console.log("If the browser didn't open, visit:");
  console.log(`https://claude.ai/oauth/authorize?fake-${process.pid}`);
  process.stdout.write('Paste code here if prompted > ');
  // Nothing below runs for a login: it ends here.
  await new Promise(() => {
    readline.createInterface({ input: process.stdin }).once('line', (line) => {
      const code = line.trim();
      if (code.startsWith('bad')) {
        console.log('OAuth error: Invalid code');
        process.exit(1);
      }
      fs.mkdirSync(folder, { recursive: true });
      fs.writeFileSync(whoFile, code);
      console.log('Login successful.');
      process.exit(0);
    });
  });
}

const arg = (name) => {
  const i = process.argv.indexOf(name);
  return i >= 0 ? process.argv[i + 1] : '';
};
const sid = arg('--session-id') || arg('--resume') || '33333333-3333-4333-8333-333333333333';
const emit = (obj) => process.stdout.write(`${JSON.stringify(obj)}\n`);

// Where Claude Code keeps the output of its background commands; the daemon reads it from there.
const sanitize = (p) => p.replace(/[^A-Za-z0-9]/g, '-');
const tasksDir = path.join(process.env.TMPDIR || '/tmp', `claude-${process.getuid()}`, sanitize(process.cwd()), sid, 'tasks');

const tasks = new Map();
const subagents = new Set();
const crons = [];
let started = 0;
let turn = 0;
// Part of every tool call's id. The real CLI's ids are unique for good; a counter alone starts again when the
// process does, and after a daemon restart a new call took the id of an old one: the thread then showed the new
// call in the old one's place, and not as something this process holds.
const run = Math.random().toString(36).slice(2, 8);

function startTask(description) {
  const id = `bg${++started}`;
  fs.mkdirSync(tasksDir, { recursive: true });
  const file = path.join(tasksDir, `${id}.output`);
  fs.writeFileSync(file, `watching: ${description}\n`);
  const t = { file, n: 0, timer: null };
  t.timer = setInterval(() => {
    t.n += 1;
    fs.appendFileSync(file, `\u001b[32mtick ${t.n}\u001b[0m\n`);
  }, 250);
  tasks.set(id, t);
  emit({ type: 'system', subtype: 'task_started', session_id: sid, task_id: id, description, task_type: 'local_bash', is_backgrounded: true });
  return id;
}

function endTask(id, status, summary) {
  const t = tasks.get(id);
  if (!t) return false;
  clearInterval(t.timer);
  tasks.delete(id);
  fs.appendFileSync(t.file, status === 'completed' ? 'finished\n' : 'stopped on request\n');
  emit({ type: 'system', subtype: 'task_notification', session_id: sid, task_id: id, status, summary, output_file: t.file });
  return true;
}

const say = (text) => {
  emit({ type: 'assistant', uuid: `a-${turn}-${Math.random().toString(36).slice(2, 8)}`, message: { id: `m-${turn}`, model: 'claude-sonnet-4-6', content: [{ type: 'text', text }] } });
  emit({ type: 'result', subtype: 'success', is_error: false, result: text, num_turns: 1, total_cost_usd: 0 });
};

readline.createInterface({ input: process.stdin }).on('line', (line) => {
  if (!line.trim()) return;
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return;
  }
  if (msg.type === 'control_request') {
    const req = msg.request ?? {};
    let response = {};
    if (req.subtype === 'initialize') {
      response = { models: [{ value: 'default', displayName: 'Sonnet', description: 'Sonnet' }], commands: [] };
    } else if (req.subtype === 'stop_task') {
      const id = String(req.task_id ?? '');
      if (!endTask(id, 'killed', 'Stopped from the app') && subagents.delete(id)) {
        emit({ type: 'system', subtype: 'task_notification', session_id: sid, task_id: id, status: 'killed', summary: 'Stopped from the app' });
      }
    }
    emit({ type: 'control_response', response: { subtype: 'success', request_id: msg.request_id, response } });
    return;
  }
  if (msg.type !== 'user') return;
  turn += 1;
  const text = (msg.message?.content ?? []).filter((b) => b.type === 'text').map((b) => b.text ?? '').join('\n');
  emit({ type: 'system', subtype: 'init', session_id: sid, model: 'claude-sonnet-4-6', permissionMode: 'default' });

  const background = [...text.matchAll(/\[background:([^\]]+)\]/g)].map((m) => m[1]);
  for (const description of background) {
    const toolId = `tu-bg-${run}-${turn}-${started + 1}`;
    emit({ type: 'assistant', uuid: `a-tool-${toolId}`, message: { id: `m-tool-${toolId}`, model: 'claude-sonnet-4-6', content: [
      { type: 'tool_use', id: toolId, name: 'Bash', input: { command: description, description, run_in_background: true } }] } });
    const id = `bg${started + 1}`;
    emit({ type: 'user', uuid: `u-${toolId}`, parent_tool_use_id: null, tool_use_result: { stdout: '', stderr: '', backgroundTaskId: id },
      message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: toolId, content: `Command running in background with ID: ${id}` }] } });
    startTask(description);
  }
  for (const m of text.matchAll(/\[schedule:([^\]]+)\]/g)) {
    const jobId = (0x1a2b3c00 + crons.length).toString(16);
    const toolId = `tu-cron-${run}-${turn}-${crons.length}`;
    crons.push(jobId);
    emit({ type: 'assistant', uuid: `a-${toolId}`, message: { id: `m-${toolId}`, model: 'claude-sonnet-4-6', content: [
      { type: 'tool_use', id: toolId, name: 'CronCreate', input: { cron: '*/10 * * * *', prompt: m[1], recurring: true } }] } });
    emit({ type: 'user', uuid: `u-${toolId}`, parent_tool_use_id: null, tool_use_result: { id: jobId, humanSchedule: 'every 10 minutes', recurring: true, durable: false },
      message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: toolId, content: `Scheduled recurring job ${jobId} (*/10 * * * *). Session-only.` }] } });
  }
  if (text.includes('[unschedule]')) {
    for (const jobId of crons.splice(0)) {
      const toolId = `tu-uncron-${run}-${turn}-${jobId}`;
      emit({ type: 'assistant', uuid: `a-${toolId}`, message: { id: `m-${toolId}`, model: 'claude-sonnet-4-6', content: [
        { type: 'tool_use', id: toolId, name: 'CronDelete', input: { id: jobId } }] } });
      emit({ type: 'user', uuid: `u-${toolId}`, parent_tool_use_id: null, tool_use_result: { id: jobId },
        message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: toolId, content: `Cancelled job ${jobId}.` }] } });
    }
  }
  if (text.includes('[finish]')) {
    for (const id of [...tasks.keys()]) endTask(id, 'completed', 'The command ended by itself');
  }
  if (text.includes('[subagent]')) {
    subagents.add(`sub${turn}`);
    emit({ type: 'system', subtype: 'task_started', session_id: sid, task_id: `sub${turn}`, description: 'Audit the tests', task_type: 'local_agent', subagent_type: 'general-purpose' });
  }
  if (text.includes('[folder]')) {
    say(`Signed in from ${process.env.CLAUDE_CONFIG_DIR || 'the default folder'}`);
    return;
  }
  say(background.length > 0 ? `Started ${background.length} in the background.` : `Done: ${text}`);
});
