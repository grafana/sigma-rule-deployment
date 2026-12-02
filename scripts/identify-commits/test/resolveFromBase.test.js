import { test } from 'node:test';
import assert from 'node:assert';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import * as identifyModule from '../identify-commits.js';

const BOT = 'github-actions[bot]';

function git(cwd, ...args) {
  return execFileSync('git', args, { cwd, encoding: 'utf8' }).trim();
}

function commit(cwd, file, author) {
  writeFileSync(join(cwd, file), `${file}\n`);
  git(cwd, 'add', file);
  git(cwd, '-c', `user.name=${author}`, '-c', `user.email=${author.replace(/\W/g, '')}@example.com`,
    'commit', '-q', '-m', `add ${file}`, '--author', `${author} <${author.replace(/\W/g, '')}@example.com>`);
  return git(cwd, 'rev-parse', 'HEAD');
}

// Builds: main(base) <- user commit <- bot commit <- user commit, with main having moved on.
function makeRepo() {
  const dir = mkdtempSync(join(tmpdir(), 'identify-commits-'));
  git(dir, 'init', '-q', '-b', 'main');
  git(dir, 'config', 'user.name', 'tester');
  git(dir, 'config', 'user.email', 'tester@example.com');
  const base = commit(dir, 'base.txt', 'tester');
  git(dir, 'checkout', '-q', '-b', 'feature');
  const user1 = commit(dir, 'rule.yml', 'user1');
  const bot = commit(dir, 'converted.json', BOT);
  const user2 = commit(dir, 'rule2.yml', 'user2');
  // Base branch advances after the PR branched off; merge-base must still be `base`.
  git(dir, 'checkout', '-q', 'main');
  commit(dir, 'main-later.txt', 'tester');
  git(dir, 'checkout', '-q', 'feature');
  // Make origin/main resolvable locally, as it is after actions/checkout.
  git(dir, 'update-ref', 'refs/remotes/origin/main', 'main');
  return { dir, base, user1, bot, user2 };
}

test('resolveFromBase - previous-ref and base-commit are the merge-base, not empty', () => {
  const repo = makeRepo();
  try {
    const results = identifyModule.resolveFromBase({
      baseBranch: 'main',
      actionsUsername: BOT,
      cwd: repo.dir
    });
    assert.strictEqual(results.baseCommit, repo.base);
    assert.strictEqual(results.previousRef, repo.base);
  } finally {
    rmSync(repo.dir, { recursive: true, force: true });
  }
});

test('resolveFromBase - manual-ref is the last automation commit', () => {
  const repo = makeRepo();
  try {
    const results = identifyModule.resolveFromBase({
      baseBranch: 'main',
      actionsUsername: BOT,
      cwd: repo.dir
    });
    assert.strictEqual(results.manualRef, repo.bot);
  } finally {
    rmSync(repo.dir, { recursive: true, force: true });
  }
});

test('resolveFromBase - manual-ref falls back to the merge-base without automation commits', () => {
  const repo = makeRepo();
  try {
    const results = identifyModule.resolveFromBase({
      baseBranch: 'main',
      actionsUsername: 'someone-else',
      cwd: repo.dir
    });
    assert.strictEqual(results.manualRef, repo.base);
  } finally {
    rmSync(repo.dir, { recursive: true, force: true });
  }
});

test('resolveFromBase - throws when the base branch cannot be resolved', () => {
  const repo = makeRepo();
  try {
    assert.throws(
      () => identifyModule.resolveFromBase({ baseBranch: 'missing', actionsUsername: BOT, cwd: repo.dir }),
      /merge-base/
    );
  } finally {
    rmSync(repo.dir, { recursive: true, force: true });
  }
});

test('resolveFromBase - throws when no base branch is given', () => {
  assert.throws(
    () => identifyModule.resolveFromBase({ baseBranch: '', actionsUsername: BOT }),
    /base branch/i
  );
});

test('getWorkspaceDir - uses GITHUB_WORKSPACE, because the script runs from the action directory', () => {
  const original = process.env.GITHUB_WORKSPACE;
  process.env.GITHUB_WORKSPACE = '/github/workspace';
  try {
    assert.strictEqual(identifyModule.getWorkspaceDir(), '/github/workspace');
  } finally {
    if (original === undefined) delete process.env.GITHUB_WORKSPACE;
    else process.env.GITHUB_WORKSPACE = original;
  }
});

test('getWorkspaceDir - falls back to the current directory', () => {
  const original = process.env.GITHUB_WORKSPACE;
  delete process.env.GITHUB_WORKSPACE;
  try {
    assert.strictEqual(identifyModule.getWorkspaceDir(), process.cwd());
  } finally {
    if (original !== undefined) process.env.GITHUB_WORKSPACE = original;
  }
});

test('identifyCommits results expose manualRef equal to previousRef in default mode', async () => {
  const octokit = {
    paginate: async () => [
      { sha: 'c1', parents: [{ sha: 'base' }], commit: { author: { name: 'user1' } } },
      { sha: 'c2', parents: [{ sha: 'c1' }], commit: { author: { name: BOT } } }
    ],
    rest: { pulls: { listCommits: { endpoint: { merge: (p) => p } } } }
  };
  const results = await identifyModule.identifyCommits(octokit, { repo: { owner: 'o', repo: 'r' } }, 1, BOT);
  assert.strictEqual(results.manualRef, results.previousRef);
});
