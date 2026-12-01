import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication } from '@playwright/test';
import {
  createHermeticDaemon,
  ensureGoBinaries,
  makeE2ETempDir,
  type HermeticDaemon,
} from './daemon-harness';

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');
const OUT_DIR = process.env.VISUAL_CLAUDE_DESKTOP_OUT || '/tmp/visual-claude-desktop';

test.describe('Claude 5h auto-resume & /low-priority E2E + visual verification', () => {
  let host: HermeticDaemon;
  let app: ElectronApplication | null = null;
  let configDir = '';

  test.beforeAll(async () => {
    ensureGoBinaries();
    host = await createHermeticDaemon('claudelimit');
  });

  test.afterAll(async () => {
    if (app) await app.close().catch(() => {});
    await host?.cleanup();
    if (configDir) fs.rmSync(configDir, { recursive: true, force: true });
  });

  test('verifies Settings toggle, ThreadInfoCard toggle, live 5h limit banner, custom prompt, and /low-priority terminal handoff', async () => {
    fs.mkdirSync(OUT_DIR, { recursive: true });
    configDir = makeE2ETempDir('claudelimit-cfg');

    const fakeClaude = path.join(host.rootDir, 'fake-claude');
    const stateFile = path.join(host.rootDir, 'fake-claude-state.json');
    fs.writeFileSync(
      fakeClaude,
      `#!/usr/bin/env python3
import json, os, sys, time

if "--version" in sys.argv:
    print("2.1.332 (Claude Code)")
    sys.exit(0)

# Interactive terminal mode (no -p): simulate Claude TUI accepting /low-priority
if "-p" not in sys.argv:
    sys.stdout.write("Claude Code v2.1.332\\n")
    sys.stdout.write("❯ Try \\"fix lint errors\\"\\n")
    sys.stdout.write("  bypass permissions on (shift+tab to cycle)\\n")
    sys.stdout.flush()
    for line in sys.stdin:
        cmd = line.strip()
        if cmd == "/low-priority":
            sys.stdout.write("Continuing now at lower priority until your limit resets at 5:00 PM.\\n❯ ")
            sys.stdout.flush()
        elif cmd:
            sys.stdout.write(f"LOWPRI_CONTINUING:{cmd}\\n❯ ")
            sys.stdout.flush()
    time.sleep(30)
    sys.exit(0)

state_file = ${JSON.stringify(stateFile)}
def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\\n")
    sys.stdout.flush()

def load_state():
    if os.path.exists(state_file):
        with open(state_file) as f:
            return json.load(f)
    return {"calls": 0}

def save_state(st):
    with open(state_file, "w") as f:
        json.dump(st, f)

sid = "22222222-2222-4222-8222-222222222222"
for i, arg in enumerate(sys.argv):
    if arg in ("--resume", "--session-id") and i + 1 < len(sys.argv):
        sid = sys.argv[i + 1]

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    t = msg.get("type")
    if t == "control_request":
        rid = msg["request_id"]
        sub = msg["request"]["subtype"]
        if sub == "initialize":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "models": [{"value": "default", "displayName": "Opus 5.5 (default)", "description": "Opus 5.5 · Best for complex tasks"}],
                        "commands": [],
                    },
                },
            })
        else:
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
    elif t == "user":
        text = "".join(b.get("text", "") for b in msg.get("message", {}).get("content", []) if b.get("type") == "text")
        st = load_state()
        st["calls"] += 1
        save_state(st)
        emit({"type": "system", "subtype": "init", "session_id": sid, "model": "claude-opus-5-5", "permissionMode": "default"})
        if st["calls"] == 1:
            resets_at = int(time.time() + 4 * 3600 + 45 * 60)
            emit({
                "type": "rate_limit_event",
                "rate_limit_info": {
                    "status": "rejected",
                    "rateLimitType": "five_hour",
                    "resetsAt": resets_at,
                    "isUsingOverage": False,
                    "lowPriorityOffer": "treatment",
                },
            })
            emit({
                "type": "assistant",
                "uuid": "a-rl",
                "error": "rate_limit",
                "message": {
                    "id": "m-rl",
                    "model": "<synthetic>",
                    "content": [{"type": "text", "text": "You've hit your limit · resets in 4h 45m"}],
                },
            })
            emit({
                "type": "result",
                "subtype": "success",
                "is_error": True,
                "result": "You've hit your limit · resets in 4h 45m",
                "num_turns": 1,
                "total_cost_usd": 0,
            })
        else:
            emit({"type": "rate_limit_event", "rate_limit_info": {"status": "allowed", "rateLimitType": "five_hour"}})
            emit({
                "type": "assistant",
                "uuid": "a-ok",
                "message": {"id": "m-ok", "model": "claude-opus-5-5", "content": [{"type": "text", "text": f"OK:{text}"}]},
            })
            emit({"type": "result", "subtype": "success", "is_error": False, "result": f"OK:{text}", "num_turns": 1, "total_cost_usd": 0})
`,
      { mode: 0o755 },
    );

    const cfgPath = path.join(host.rootDir, 'cfg', 'agentc', 'config.json');
    const cfg = JSON.parse(fs.readFileSync(cfgPath, 'utf8'));
    cfg.claudePath = fakeClaude;
    fs.writeFileSync(cfgPath, JSON.stringify(cfg, null, 2), { mode: 0o600 });

    await host.start();

    app = await electron.launch({
      args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
      env: {
        ...process.env,
        AGENTC_DESKTOP_TEST: '1',
        AGENTC_DESKTOP_CONFIG_DIR: configDir,
        AGENTC_LOCAL_SOCK: host.socketPath,
      },
    });
    const win = await app.firstWindow();
    await win.waitForLoadState('domcontentloaded');
    await win.setViewportSize({ width: 1440, height: 900 });

    // Pair local hermetic daemon
    await win.getByTestId('empty-pair-btn').click();
    await expect(win.getByTestId('pair-modal')).toBeVisible();
    await win.getByTestId('one-click-local-pair-btn').click();
    await expect(win.getByTestId('pair-modal')).toBeHidden();

    // 1. Enable global "Auto-resume Claude sessions after 5-hour limit" in Settings
    await win.getByTestId('open-settings-btn').click();
    await expect(win.getByTestId('settings-claude-auto-resume')).toBeVisible();
    await win.getByTestId('settings-claude-auto-resume').locator('input[type="checkbox"]').check();
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_settings_claude_autoresume.png') });
    await win.getByTestId('settings-close-btn').click();

    // 2. Create a new Claude session and send a prompt that hits the 5-hour limit
    await win.getByTestId('new-thread-btn').click();
    await expect(win.getByTestId('draft-view')).toBeVisible();
    await win.getByTestId('model-picker-btn').click();
    await win.getByRole('button', { name: /Claude Code/i }).first().click();
    await win.keyboard.press('Escape');

    const composer = win.getByTestId('composer-textarea');
    await composer.fill('Refactor payment webhooks');
    await win.getByTestId('composer-send-btn').click();

    // 3. Expect live ClaudeLimitBanner showing scheduled auto-resume with exact blocked prompt
    const banner = win.getByTestId('claude-limit-banner');
    await expect(banner).toBeVisible({ timeout: 15000 });
    await expect(banner).toContainText('Auto-resuming in');
    await expect(banner).toContainText('Refactor payment webhooks');
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_claude_limit_banner.png') });

    // 4. Test inline custom prompt edit
    await win.getByTestId('claude-banner-edit-prompt-btn').click();
    await win.getByTestId('claude-banner-prompt-input').fill('Continue webhook migration and run tests');
    await win.getByTestId('claude-banner-prompt-save-btn').click();
    await expect(banner).toContainText('Continue webhook migration');

    // 5. Test /low-priority button hands off to managed interactive terminal tab
    await win.getByTestId('claude-banner-lowpriority-btn').click();
    await expect(win.getByText(/claude \(low-priority\)/i).first()).toBeVisible({ timeout: 15000 });
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_claude_low_priority_terminal.png') });
  });
});
