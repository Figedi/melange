#!/usr/bin/env node
// MEL-003. pnpm installs source only. Build once per installed revision and
// platform, outside any application request or isolated compiler process.
const { execFileSync, spawnSync } = require('node:child_process');
const { existsSync, mkdirSync, mkdtempSync, renameSync, rmSync } = require('node:fs');
const { join } = require('node:path');
const { version } = require('./package.json');

function binaryPath() {
  const dir = join(__dirname, '.native', version, process.platform + '-' + process.arch);
  const executable = join(dir, process.platform === 'win32' ? 'melange.exe' : 'melange');
  if (existsSync(executable)) return executable;
  mkdirSync(dir, { recursive: true });
  const temp = mkdtempSync(join(dir, 'build-'));
  try {
    const output = join(temp, 'compiler');
    execFileSync('go', [
      'build', '-mod=readonly', '-buildvcs=false', '-trimpath',
      '-ldflags', '-s -w -X github.com/pthm/melange/internal/version.Version=' + version,
      '-o', output, '.',
    ], { cwd: __dirname, stdio: 'inherit', env: { ...process.env, GOWORK: 'off', CGO_ENABLED: '0' } });
    renameSync(output, executable);
  } finally {
    rmSync(temp, { recursive: true, force: true });
  }
  return executable;
}

module.exports = { binaryPath, version };

if (require.main === module) {
  const result = spawnSync(binaryPath(), process.argv.slice(2), { stdio: 'inherit' });
  if (result.error) throw result.error;
  process.exitCode = result.status ?? 1;
}
