import path from 'path';

export interface LoginAdapter {
  argv: string[];
  url: RegExp;
  // The code the person types on the vendor's page. Absent: the page gives the
  // person a code to paste back.
  code?: RegExp;
  // The credential, printed by the CLI or written to a file below the home.
  credential: { printed: RegExp } | { file: string };
  // What a CLI prints when it refuses the code and stays open.
  refused?: RegExp;
}

export const loginAdapters: Record<string, LoginAdapter> = {
  claude: {
    argv: ['claude', 'setup-token'],
    url: /https:\/\/claude\.(?:ai|com)\/\S*oauth\/authorize\?\S+/,
    credential: { printed: /sk-ant-oat\d+-[\w-]+/ },
    refused: /OAuth error: [^\r\n]+/,
  },
  codex: {
    argv: ['codex', 'login', '--device-auth'],
    url: /https:\/\/auth\.openai\.com\/\S+/,
    code: /\b[A-Z0-9]{4}-[A-Z0-9]{4,6}\b/,
    credential: { file: '.codex/auth.json' },
  },
  agy: {
    argv: ['agy', 'login', '--no-browser'],
    url: /https:\/\/accounts\.google\.com\/\S+/,
    credential: { file: '.gemini/antigravity-cli/antigravity-oauth-token-unified' },
  },
};

export function loginEnv(home: string, env: Record<string, string | undefined>) {
  return {
    ...env,
    HOME: home,
    AGY_HOME: home,
    CODEX_HOME: path.join(home, '.codex'),
    CLAUDE_CONFIG_DIR: path.join(home, '.claude'),
    TERM: 'xterm-256color',
  };
}
