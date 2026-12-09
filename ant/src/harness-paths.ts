import path from 'path';

export function claudeConfigDir(home: string, env: Record<string, string | undefined>): string {
  return env.CLAUDE_CONFIG_DIR || path.join(home, '.claude');
}

export function codexHomeDir(home: string, env: Record<string, string | undefined>): string {
  return env.CODEX_HOME || path.join(home, '.codex');
}
