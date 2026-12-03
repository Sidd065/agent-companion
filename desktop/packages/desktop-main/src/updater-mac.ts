import { execFile } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { MAC_BUNDLE_ID } from './updater-core.js';

/**
 * Replacing the Mac app with a newer one, from the archive a release carries.
 *
 * A Mac app is a folder ("Agent Companion.app"). The new one is unpacked, checked to be this app in the
 * announced version, copied next to the old one and then swapped with it by two renames, so that there is
 * never half an app in place: the old one, or the new one. The running program keeps working from the files it
 * has open; the next start is the new version.
 */

function run(cmd: string, args: string[], timeoutMs = 120_000): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile(cmd, args, { timeout: timeoutMs, maxBuffer: 4 * 1024 * 1024 }, (err, stdout, stderr) =>
      err ? reject(new Error(`${path.basename(cmd)}: ${String(stderr || err.message).trim()}`)) : resolve(String(stdout)),
    );
  });
}

/** One value of an app's Info.plist; '' when it is not there. */
async function plistValue(bundle: string, key: string): Promise<string> {
  try {
    return (await run('/usr/libexec/PlistBuddy', ['-c', `Print :${key}`, path.join(bundle, 'Contents', 'Info.plist')], 20_000)).trim();
  } catch {
    return '';
  }
}

/**
 * Removes a file or a folder with everything in it.
 *
 * Inside Electron, Node's file functions read an `.asar` archive as if it were a folder, also when deleting:
 * removing a folder that holds an app then fails at its `app.asar` ("not a directory"). That reading is
 * switched off for the removal.
 */
export function removeTree(target: string): void {
  const proc = process as NodeJS.Process & { noAsar?: boolean };
  const was = proc.noAsar;
  proc.noAsar = true;
  try {
    fs.rmSync(target, { recursive: true, force: true });
  } finally {
    proc.noAsar = was;
  }
}

/** A problem the user can get past by installing the downloaded file themselves. */
const manual = (message: string) => Object.assign(new Error(message), { manual: true });

export interface MacInstall {
  /** The downloaded, checksum-verified archive. */
  zip: string;
  /** The app to replace: "/Applications/Agent Companion.app". */
  bundle: string;
  /** The version the release announced. */
  version: string;
  /** A folder of the app's own to unpack in. */
  workDir: string;
}

export async function installMacBundle({ zip, bundle, version, workDir }: MacInstall): Promise<void> {
  const stage = path.join(workDir, 'unpacked');
  removeTree(stage);
  fs.mkdirSync(stage, { recursive: true, mode: 0o700 });
  try {
    // ditto is what the Finder uses: it keeps the links, flags and signatures an app is made of.
    await run('/usr/bin/ditto', ['-x', '-k', zip, stage]);
    const name = fs.readdirSync(stage).find((f) => f.endsWith('.app'));
    if (!name) throw new Error('The downloaded archive holds no app. Nothing was installed.');
    const next = path.join(stage, name);

    // This app, in the announced version, before anything is touched.
    const [id, got] = await Promise.all([plistValue(next, 'CFBundleIdentifier'), plistValue(next, 'CFBundleShortVersionString')]);
    if (id !== MAC_BUNDLE_ID || got !== version) {
      throw new Error('The downloaded app is not the expected version of this app. Nothing was installed.');
    }

    // Beside the old one, so that the swap is two renames on the same disk.
    const incoming = `${bundle}.update`;
    const outgoing = `${bundle}.old`;
    try {
      removeTree(incoming);
      removeTree(outgoing);
      await run('/usr/bin/ditto', [next, incoming]);
      fs.renameSync(bundle, outgoing);
      try {
        fs.renameSync(incoming, bundle);
      } catch (err) {
        fs.renameSync(outgoing, bundle); // put the old one back: never leave no app at all
        throw err;
      }
    } catch (err) {
      try {
        removeTree(incoming);
      } catch {
        // nothing was put there, or it cannot be taken away either
      }
      // Not allowed to write there (an account without the right to change /Applications), or a read-only disk.
      throw manual(`The app could not replace ${bundle}: ${(err as Error).message}. The new version is downloaded and checked; you can install it yourself.`);
    }
    // The old one is no longer needed. If it cannot be removed (something still holds it), it does no harm.
    try {
      removeTree(outgoing);
    } catch {
      // left behind
    }
  } finally {
    try {
      removeTree(stage);
    } catch {
      // the next update clears it
    }
  }
}
