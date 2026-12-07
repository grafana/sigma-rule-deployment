import { test } from 'node:test';
import assert from 'node:assert';
import * as identifyModule from '../identify-commits.js';

test('identifyCommits - PR with automation commits', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      // Simulate PR commits: base -> user1 -> automation -> user2 -> automation
      return [
        {
          sha: 'commit1',
          parents: [{ sha: 'base_commit' }],
          commit: { author: { name: 'user1' } }
        },
        {
          sha: 'commit2',
          parents: [{ sha: 'commit1' }],
          commit: { author: { name: 'github-actions[bot]' } }
        },
        {
          sha: 'commit3',
          parents: [{ sha: 'commit2' }],
          commit: { author: { name: 'user2' } }
        },
        {
          sha: 'commit4',
          parents: [{ sha: 'commit3' }],
          commit: { author: { name: 'github-actions[bot]' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'github-actions[bot]'
  );

  assert.strictEqual(results.baseCommit, 'base_commit');
  assert.strictEqual(results.firstCommit, 'commit1');
  assert.strictEqual(results.lastCommit, 'commit4');
  assert.strictEqual(results.previousCommit, 'commit4');
  assert.strictEqual(results.previousRef, 'commit4');
});

test('identifyCommits - PR without automation commits', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      return [
        {
          sha: 'commit1',
          parents: [{ sha: 'base_commit' }],
          commit: { author: { name: 'user1' } }
        },
        {
          sha: 'commit2',
          parents: [{ sha: 'commit1' }],
          commit: { author: { name: 'user2' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'github-actions[bot]'
  );

  assert.strictEqual(results.baseCommit, 'base_commit');
  assert.strictEqual(results.firstCommit, 'commit1');
  assert.strictEqual(results.lastCommit, '');
  assert.strictEqual(results.previousCommit, 'base_commit');
  assert.strictEqual(results.previousRef, 'base_commit');
});

test('identifyCommits - PR with single commit', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      return [
        {
          sha: 'commit1',
          parents: [{ sha: 'base_commit' }],
          commit: { author: { name: 'user1' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'github-actions[bot]'
  );

  assert.strictEqual(results.baseCommit, 'base_commit');
  assert.strictEqual(results.firstCommit, 'commit1');
  assert.strictEqual(results.lastCommit, '');
  assert.strictEqual(results.previousCommit, 'base_commit');
  assert.strictEqual(results.previousRef, 'base_commit');
});

test('identifyCommits - PR with only automation commits', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      return [
        {
          sha: 'commit1',
          parents: [{ sha: 'base_commit' }],
          commit: { author: { name: 'github-actions[bot]' } }
        },
        {
          sha: 'commit2',
          parents: [{ sha: 'commit1' }],
          commit: { author: { name: 'github-actions[bot]' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'github-actions[bot]'
  );

  assert.strictEqual(results.baseCommit, 'base_commit');
  assert.strictEqual(results.firstCommit, 'commit1');
  assert.strictEqual(results.lastCommit, 'commit2');
  assert.strictEqual(results.previousCommit, 'commit2');
  assert.strictEqual(results.previousRef, 'commit2');
});

test('identifyCommits - PR with commit without parent (edge case)', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      // First commit has no parent (initial commit)
      return [
        {
          sha: 'commit1',
          parents: [],
          commit: { author: { name: 'user1' } }
        },
        {
          sha: 'commit2',
          parents: [{ sha: 'commit1' }],
          commit: { author: { name: 'user2' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'github-actions[bot]'
  );

  // When first commit has no parent, baseCommit is empty
  // When we process commit2 (which has commit1 as parent), firstCommit gets set to commit2
  assert.strictEqual(results.baseCommit, 'commit1');
  assert.strictEqual(results.firstCommit, 'commit2');
  assert.strictEqual(results.lastCommit, '');
  assert.strictEqual(results.previousCommit, 'commit1');
  assert.strictEqual(results.previousRef, 'commit1');
});

test('identifyCommits - custom actions username', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      return [
        {
          sha: 'commit1',
          parents: [{ sha: 'base_commit' }],
          commit: { author: { name: 'user1' } }
        },
        {
          sha: 'commit2',
          parents: [{ sha: 'commit1' }],
          commit: { author: { name: 'custom-bot' } }
        }
      ];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  const results = await identifyModule.identifyCommits(
    mockOctokit,
    context,
    123,
    'custom-bot'
  );

  assert.strictEqual(results.baseCommit, 'base_commit');
  assert.strictEqual(results.firstCommit, 'commit1');
  assert.strictEqual(results.lastCommit, 'commit2');
  assert.strictEqual(results.previousCommit, 'commit2');
  assert.strictEqual(results.previousRef, 'commit2');
});

test('identifyCommits - throws when the API returns no commits', async () => {
  const mockOctokit = {
    paginate: async (endpoint) => {
      return [];
    },
    rest: {
      pulls: {
        listCommits: {
          endpoint: {
            merge: (params) => params
          }
        }
      }
    }
  };

  const context = {
    repo: { owner: 'test-owner', repo: 'test-repo' }
  };

  await assert.rejects(
    () => identifyModule.identifyCommits(mockOctokit, context, 123, 'github-actions[bot]'),
    /No commits were returned for pull request #123/
  );
});

function fromBaseOctokit({ calls = [], mergeBase = 'merge_base_sha' } = {}) {
  return {
    paginate: async () => [
      { sha: 'commit1', parents: [{ sha: 'first_parent' }], commit: { author: { name: 'user1' } } },
      { sha: 'commit2', parents: [{ sha: 'commit1' }], commit: { author: { name: 'github-actions[bot]' } } }
    ],
    rest: {
      pulls: {
        listCommits: { endpoint: { merge: (params) => params } },
        get: async (params) => {
          calls.push(['pulls.get', params]);
          return { data: { base: { sha: 'base_tip' }, head: { sha: 'head_tip' } } };
        }
      },
      repos: {
        compareCommitsWithBasehead: async (params) => {
          calls.push(['compare', params]);
          return { data: { merge_base_commit: { sha: mergeBase } } };
        }
      }
    }
  };
}

const fromBaseContext = { repo: { owner: 'test-owner', repo: 'test-repo' } };

test('identifyCommits - fromBase sets base-commit to the merge-base from the compare API', async () => {
  const calls = [];
  const results = await identifyModule.identifyCommits(
    fromBaseOctokit({ calls }), fromBaseContext, 123, 'github-actions[bot]', { fromBase: true }
  );

  assert.strictEqual(results.baseCommit, 'merge_base_sha');
  const compare = calls.find(([name]) => name === 'compare')[1];
  assert.strictEqual(compare.basehead, 'base_tip...head_tip');
  assert.strictEqual(compare.owner, 'test-owner');
  assert.strictEqual(compare.repo, 'test-repo');
  assert.strictEqual(calls.find(([name]) => name === 'pulls.get')[1].pull_number, 123);
});

test('identifyCommits - fromBase leaves previous-ref as the last automation commit', async () => {
  const results = await identifyModule.identifyCommits(
    fromBaseOctokit(), fromBaseContext, 123, 'github-actions[bot]', { fromBase: true }
  );

  assert.strictEqual(results.previousRef, 'commit2');
  assert.strictEqual(results.lastCommit, 'commit2');
  assert.strictEqual(results.firstCommit, 'commit1');
});

test('identifyCommits - without fromBase never calls the compare API', async () => {
  const calls = [];
  const results = await identifyModule.identifyCommits(
    fromBaseOctokit({ calls }), fromBaseContext, 123, 'github-actions[bot]'
  );

  assert.strictEqual(results.baseCommit, 'first_parent');
  assert.deepStrictEqual(calls, []);
});

test('identifyCommits - fromBase throws when the compare API returns no merge-base', async () => {
  const octokit = fromBaseOctokit();
  octokit.rest.repos.compareCommitsWithBasehead = async () => ({ data: {} });

  await assert.rejects(
    () => identifyModule.identifyCommits(octokit, fromBaseContext, 123, 'github-actions[bot]', { fromBase: true }),
    /merge-base/
  );
});

