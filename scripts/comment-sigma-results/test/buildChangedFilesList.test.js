import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { buildChangedFilesList } from '../lib/comment-body.js';

const cases = [
  ['ordinary.json', 'ordinary.json'],
  ['example rule.json', 'example%20rule.json'],
  ['file#2.json', 'file%232.json'],
  ['file?2.json', 'file%3F2.json'],
];

for (const [filename, encodedFilename] of cases) {
  test(`buildChangedFilesList links to ${filename}`, (t) => {
    const directory = mkdtempSync(path.join(tmpdir(), 'sigma-comment-'));
    const previousRuleDirectory = process.env.RULE_DIRECTORY_PATH;
    t.after(() => {
      if (previousRuleDirectory === undefined) {
        delete process.env.RULE_DIRECTORY_PATH;
      } else {
        process.env.RULE_DIRECTORY_PATH = previousRuleDirectory;
      }
      rmSync(directory, { recursive: true, force: true });
    });
    process.env.RULE_DIRECTORY_PATH = directory;
    mkdirSync(path.join(directory, 'conversions'));
    const file = `conversions/${filename}`;
    writeFileSync(path.join(directory, file), JSON.stringify({ title: 'Example rule' }));

    const repoUrl = 'https://github.com/example/rules';
    assert.equal(
      buildChangedFilesList([file], repoUrl, 'example-branch'),
      `- [Example rule](${repoUrl}/blob/example-branch/conversions/${encodedFilename})`
    );
  });
}
