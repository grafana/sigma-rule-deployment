# detect-changed-files

Lists the files a push added, modified or deleted, for the deploy action. It replaces the external `step-security/changed-files` action.

## Inputs

| Variable        | Description                                                                                          |
| --------------- | ---------------------------------------------------------------------------------------------------- |
| `BEFORE_SHA`    | The commit before the push (`github.event.before`). Empty, all zeros, or unavailable falls back to `HEAD^`. |
| `GITHUB_OUTPUT` | File the outputs are appended to. Set by GitHub Actions.                                             |

## Outputs

`added_files`, `modified_files` and `deleted_files`, each a space-separated list of paths.

- A rename is reported as one deletion and one addition.
- Copy detection is off, so a copy is reported as an addition.
- File names containing spaces are not supported, because the lists are space-separated.

## Tests

```bash
node --test scripts/detect-changed-files/test/*.test.mjs
```
