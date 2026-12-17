import { existsSync, readFileSync, unlinkSync } from 'node:fs';
import { join } from 'node:path';

const stateFile = join(__dirname, '.test-state.json');

// The stack stops its children and removes its store container on SIGTERM.
export default async function globalTeardown(): Promise<void> {
  if (!existsSync(stateFile)) return;
  const { pid } = JSON.parse(readFileSync(stateFile, 'utf8'));
  try {
    process.kill(pid, 'SIGTERM');
  } catch {
    /* already gone */
  }
  for (let i = 0; i < 100; i++) {
    try {
      process.kill(pid, 0);
    } catch {
      break;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  unlinkSync(stateFile);
}
