import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const script = fileURLToPath(new URL('../detect-changed-files.sh', import.meta.url));
const ZERO_SHA = '0'.repeat(40);

function git(cwd, ...args) {
  return execFileSync('git', args, { cwd, encoding: 'utf8', stdio: 'pipe' }).trim();
}

// Creates a repository; each entry is a map of path -> content (null deletes the file)
// that becomes one commit.
function makeRepo(commits) {
  const dir = mkdtempSync(join(tmpdir(), 'detect-changed-'));
  git(dir, 'init', '-q', '-b', 'main');
  git(dir, 'config', 'user.email', 'test@example.com');
  git(dir, 'config', 'user.name', 'Test');
  git(dir, 'config', 'commit.gpgsign', 'false');
  const shas = [];
  for (const files of commits) {
    for (const [path, content] of Object.entries(files)) {
      if (content === null) {
        git(dir, 'rm', '-q', path);
      } else {
        mkdirSync(dirname(join(dir, path)), { recursive: true });
        writeFileSync(join(dir, path), content);
        git(dir, 'add', path);
      }
    }
    git(dir, 'commit', '-q', '-m', `commit ${shas.length}`);
    shas.push(git(dir, 'rev-parse', 'HEAD'));
  }
  return { dir, shas };
}

function run(dir, beforeSha) {
  const out = join(dir, '.github-output');
  writeFileSync(out, '');
  const stdout = execFileSync('bash', [script], {
    cwd: dir,
    encoding: 'utf8',
    stdio: 'pipe',
    env: { ...process.env, BEFORE_SHA: beforeSha, GITHUB_OUTPUT: out },
  });
  const outputs = {};
  for (const line of readFileSync(out, 'utf8').split('\n')) {
    const i = line.indexOf('=');
    if (i > 0) outputs[line.slice(0, i)] = line.slice(i + 1);
  }
  return { outputs, stdout };
}

function withRepo(commits, fn) {
  const repo = makeRepo(commits);
  try {
    fn(repo);
  } finally {
    rmSync(repo.dir, { recursive: true, force: true });
  }
}

test('reports added, modified and deleted files between before and HEAD', () => {
  withRepo(
    [
      { 'a/keep.json': '1', 'a/modify.json': '1', 'a/delete.json': '1' },
      { 'a/new.json': '1', 'a/modify.json': '2', 'a/delete.json': null },
    ],
    ({ dir, shas }) => {
      const { outputs } = run(dir, shas[0]);
      assert.equal(outputs.added_files, 'a/new.json');
      assert.equal(outputs.modified_files, 'a/modify.json');
      assert.equal(outputs.deleted_files, 'a/delete.json');
    },
  );
});

test('spans several commits in a single push', () => {
  withRepo(
    [{ 'x.json': '1' }, { 'a.json': '1' }, { 'b.json': '1' }, { 'a.json': '2' }],
    ({ dir, shas }) => {
      const { outputs } = run(dir, shas[0]);
      assert.equal(outputs.added_files, 'a.json b.json');
      assert.equal(outputs.modified_files, '');
    },
  );
});

test('reports a rename as one deletion and one addition', () => {
  const content = 'identical content that git would detect as a rename\n'.repeat(5);
  withRepo(
    [{ 'old.json': content }, { 'old.json': null, 'new.json': content }],
    ({ dir, shas }) => {
      const { outputs } = run(dir, shas[0]);
      assert.equal(outputs.added_files, 'new.json');
      assert.equal(outputs.deleted_files, 'old.json');
      assert.equal(outputs.modified_files, '');
    },
  );
});

test('reports no changes when before equals HEAD', () => {
  withRepo([{ 'a.json': '1' }, { 'b.json': '1' }], ({ dir, shas }) => {
    const { outputs } = run(dir, shas[1]);
    assert.deepEqual(outputs, {
      added_files: '',
      modified_files: '',
      deleted_files: '',
    });
  });
});

const fallbacks = [
  { name: 'is empty', before: '', warns: false },
  { name: 'is all zeros (new branch)', before: ZERO_SHA, warns: false },
  { name: 'is not in the clone (force push)', before: 'f'.repeat(40), warns: true },
];

for (const { name, before, warns } of fallbacks) {
  test(`falls back to the previous commit when before ${name}`, () => {
    withRepo([{ 'a.json': '1' }, { 'b.json': '1' }], ({ dir }) => {
      const { outputs, stdout } = run(dir, before);
      assert.equal(outputs.added_files, 'b.json');
      assert.equal(stdout.includes('::warning::'), warns);
    });
  });
}

test('treats every file as added when HEAD is the first commit', () => {
  withRepo([{ 'a.json': '1', 'b.json': '1' }], ({ dir }) => {
    const { outputs } = run(dir, ZERO_SHA);
    assert.equal(outputs.added_files, 'a.json b.json');
  });
});

test('does not quote or escape unusual but valid file names', () => {
  withRepo([{ 'x.json': '1' }, { 'dir/ünï.json': '1' }], ({ dir, shas }) => {
    assert.equal(run(dir, shas[0]).outputs.added_files, 'dir/ünï.json');
  });
});
