// One-time rename for a fresh checkout. Keep the generated trees owned by make generate.
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, renameSync, writeFileSync } from 'node:fs';

function git(...args) {
  return execFileSync('git', args, { encoding: 'utf8' });
}

const { NAME: name = '', MODULE: modulePath = '' } = process.env;
if (!/^[a-z][a-z0-9-]*$/.test(name) || name.endsWith('-') || name === 'skeleton') {
  throw new Error('Choose a new NAME using lowercase letters, digits and internal hyphens, starting with a letter');
}
if (
  !/^(?:[a-z0-9-]+\.)+[a-z]+(?:\/[A-Za-z0-9_-][A-Za-z0-9._-]*)+$/.test(modulePath) ||
  modulePath.split('/').some(part => part.endsWith('.')) ||
  /\/v(?:0\d*|1|[\d.]*\.[\d.]*)$/.test(modulePath)
) {
  throw new Error('Set MODULE to a Go module path such as github.com/your-org/myapp');
}
if (git('status', '--porcelain'))
  throw new Error('Start from a clean checkout so the rename can be reviewed and undone');
if (!readFileSync('go.mod', 'utf8').startsWith('module github.com/savid/skeleton\n')) {
  throw new Error('This checkout has already been initialized');
}

// make generate and make fmt run after the rename; fail before it if they cannot.
for (const tool of ['go', 'golangci-lint']) {
  try {
    execFileSync(tool, ['version'], { stdio: 'ignore' });
  } catch {
    throw new Error(`${tool} is not on PATH; install the versions in .tool-versions`);
  }
}

const target = `cmd/${name}d`;
if (existsSync(target)) throw new Error(`${target} already exists`);

const files = git('grep', '-Ilz', '-F', 'skeleton', '--', '.', ':!scripts/init.mjs', ':!api/rest', ':!web/src/api');
for (const file of files.split('\0').filter(Boolean)) {
  const source = readFileSync(file, 'utf8');
  const updated = source.replace(/github\.com\/savid\/skeleton|skeleton/g, match =>
    match === 'skeleton' ? name : modulePath
  );
  writeFileSync(file, updated);
}
renameSync('cmd/skeletond', target);
console.log(
  `Renamed the daemon to ${name}d and the Go module to ${modulePath}. Review .github/CODEOWNERS before publishing.`
);
