# Ariadne

A research workbench for exploring alternative analyses and tracing a result back to its evidence.

In Greek mythology, [Ariadne gave Theseus a thread](https://www.theacropolismuseum.gr/en/node/1015) so he could retrace his way out of the Labyrinth. In this workbench, a researcher can follow a coefficient back through the model, sample and cleaning decisions to the original observation.

## The first research task

A set of comments has identical wording. Are they duplicate records, or did different people use the same template?

1. Reproduce the original estimate with the existing script.
2. Open the affected observations from the research tree.
3. Try a local exception and a dataset-wide rule on separate branches.
4. Compare membership, denominators and estimates. Adopt only the intended change.
5. Reopen the decision tomorrow with its evidence and alternatives intact.

The [product task book](docs/TASKBOOK.md) describes the planned workbench. This repository now includes the first command-line tool, `ariadne baseline`. It reproduces a prior estimate from existing scripts and leaves a verifiable run record. The desktop workbench is still to be built.

## Reproduce an existing estimate

You need macOS and these tools to build and run `ariadne`:

- Go 1.27 or newer
- Python 3
- R (`Rscript`)
- Git

To get the five-line `compare` output below, your local R must report `R version 4.5.3 (2026-03-11)`. Check your version string with `Rscript --vanilla -e 'cat(R.version.string)'`. When the string differs, `compare` prints `provenance fail` and `reproduced false`, and `accept` exits `2` unless you pass `-note`. The end-to-end tests in `make ci` also fail in that environment.

In the synthetic examples, the first stage calls the system `/usr/bin/python3`. The second stage uses only base R packages.

Build `ariadne` from the repository root:

```sh
go build -o ariadne ./cmd/ariadne
```

A manifest is a JSON file that records scripts, inputs, their `sha256` hashes and the commands to run. It also defines rules to extract lines from the output, tolerances and the researcher's confirmation digest. See [`examples/p01-synthetic/correct/manifest.json`](examples/p01-synthetic/correct/manifest.json) for a complete example.

Run the synthetic example in three steps:

1. Execute the manifest and write the run record:

   ```sh
   ./ariadne baseline run -manifest examples/p01-synthetic/correct/manifest.json -runs ../ariadne-runs
   ```

   The `-runs` directory must be outside the manifest directory. The last line of `run` output prints `run <run_id> sha256 <sha256 of run.json>`.

2. Compare the run against the reference using `<run_id>` from step 1:

   ```sh
   ./ariadne baseline compare ../ariadne-runs/<run_id>
   ```

   For the correct fixture, `compare` prints:

   ```text
   runs pass
   numeric pass
   provenance pass
   membership pass
   reproduced true
   ```

3. Accept the run as your baseline:

   ```sh
   ./ariadne baseline accept ../ariadne-runs/<run_id> -by "<your name>"
   ```

Three synthetic fixtures under `examples/p01-synthetic/` show different outcomes:

- `correct/` should reproduce the reference estimate.
- `wrong-script/` drops one more product in its R script. The target coefficient moves by less than 0.001, but `compare` reports N 234 against the reference 240, six missing sample keys and a changed `estimate.R` hash.
- `transcribed/` has only a small synthetic table image and no runnable script, so the run ends as `not_run` and nothing can be reproduced.

The table below lists all four `ariadne baseline` commands and their exit codes.

| Command | Purpose | Exit codes |
| --- | --- | --- |
| `ariadne baseline run -manifest <path> -runs <dir>` | Run a manifest and write a run record. | `0` for `succeeded` or `not_run`. `1` for `failed` or `timed_out`. `2` for `refused`, or when the run record cannot be written safely. |
| `ariadne baseline compare <run-dir>` | Verify a run record and compare it against the reference. | `0` when integrity verification passes, writing `comparison.json` regardless of the four check outcomes. `2` when the run directory is invalid or verification fails, writing no files. |
| `ariadne baseline accept <run-dir> -by <name> [-note <text>]` | Adopt a run as the baseline. You can accept a run only once. | `0` on success. `2` on any rejection. |
| `ariadne baseline digest -manifest <path>` | Print the confirmation digest to enter when you confirm a manifest. Read-only. | `0` on success. `2` when the manifest cannot be read or is invalid. |

The `compare` command reports only the four checks (`runs`, `numeric`, `provenance`, `membership`) and any gaps. A run counts as `reproduced` only when all four checks `pass`. You decide whether to adopt a run as the baseline by running `accept`. When a run is not `reproduced`, `accept` requires `-note` to record your reason.

## Contributing from a Mac

Use macOS, Go 1.27 or newer, Git, Make and Python 3.9 or newer. When the repository has a `go.mod`, `make ci` also runs `go build`, `go vet` and `go test`. Run the setup command once in each clone to enable the repository's [pre-push hook](https://git-scm.com/docs/githooks#_pre_push).

```sh
make setup
make ci
```

Stage the files you intend to publish before running `make ci`. It checks a clean snapshot of the Git index. When you run `git push`, the hook checks each outgoing tip on your Mac. A failure stops the push. The checks themselves never publish anything.

Read the [local CI policy](docs/TASKBOOK.md#macos-ci) for the checks, supported environment and publication boundary.
