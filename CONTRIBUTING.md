# Contributing

## Before you open a pull request

```sh
make test
```

It runs `go vet`, `gofmt -l` and every test on the scripted mock model. It
needs Go, `git` and `bwrap` (bubblewrap), and no key, no browser and no
network service. A pull request is merged only when it passes.

## What a change looks like

- One change per pull request. The commit message is one line that says what
  changed and why.
- A change in behaviour comes with a test that fails without it.
- Comments say what the reader cannot see in the code: an invariant, a
  non-obvious reason, a limit. One to three lines. The history of a change
  belongs in the commit message.
- `prompts/*.md` and the descriptions in `internal/prompts/schema` are what
  the model reads. A test pins the tool descriptions by hash
  (`internal/contract`). When you change one on purpose, run
  `WRITE_TABLE_GOLDEN=1 go test ./internal/contract` and say in the pull
  request what the model does differently.
- Tool results say what happened. They do not tell the model what to do next;
  that belongs in prompt text.
- Test data is invented. Do not add a real name, address, phone number,
  booking reference or captured page.

## Tests that cost money

`make live` and the trial gate (`scripts/trial-gate.sh`) call a real model.
They are not part of `make test`, and nobody is asked to run them for a pull
request.
