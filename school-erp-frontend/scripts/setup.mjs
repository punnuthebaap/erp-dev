import { copyFileSync, existsSync, mkdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

/**
 * Cross-platform `cp .env.example .env.local`.
 *
 * Windows `cmd.exe` has no `cp`, and PowerShell wants `Copy-Item`, so a shell
 * command in package.json would only work on some machines. Node is already a
 * hard dependency of this repo, so it is the one thing guaranteed to be present.
 */
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');

const files = [['apps/web/.env.example', 'apps/web/.env.local']];

let created = 0;
for (const [from, to] of files) {
  const src = join(root, from);
  const dst = join(root, to);

  if (!existsSync(src)) {
    console.warn(`skip  ${to}  (missing ${from})`);
    continue;
  }
  if (existsSync(dst)) {
    console.log(`keep  ${to}  (already exists)`);
    continue;
  }

  mkdirSync(dirname(dst), { recursive: true });
  copyFileSync(src, dst);
  console.log(`write ${to}`);
  created++;
}

console.log(
  created > 0
    ? '\nenv files ready. next: npm run web'
    : '\nnothing to do. next: npm run web',
);
