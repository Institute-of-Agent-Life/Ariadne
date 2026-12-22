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

The [product task book](docs/TASKBOOK.md) describes the planned workbench. This repository now includes the first command-line tool, `ariadne baseline`. It reproduces a prior estimate from existing scripts and leaves a verifiable run record. The repository also includes a desktop app that [walks a coefficient back to the comments behind it](#walk-a-coefficient-back-to-its-comments).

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

<a id="walk-a-coefficient-back-to-its-comments"></a>

## Walk a coefficient back to its comments

The desktop app under `desktop/` and the local API `ariadne serve` let you click a coefficient and walk back through the sample and cleaning rules to the original comments.

In addition to the tools above, you need Node.js and npm (tested with Node.js 22.17.1 and npm 10.9.2). The first `npm ci` needs network access. It downloads packages from the npm registry, the `meniscus-glass` package from GitHub (tag `v0.2.3`) and the Electron 42.11.16 binary from GitHub releases.

Run these commands from the repository root:

```sh
go build -o ariadne ./cmd/ariadne
for m in examples/p02-three-maps/t01/*.manifest.json examples/p02-three-maps/v86/*.manifest.json; do
  ./ariadne baseline run -manifest "$m" -runs ../ariadne-p02-runs
done
mkdir -p ../ariadne-p02-workspace
cd desktop
npm ci
npm run build
ARIADNE_BIN=../ariadne ARIADNE_RUNS=../../ariadne-p02-runs ARIADNE_WORKSPACE=../../ariadne-p02-workspace npx electron .
```

The loop runs the ten manifests in `examples/p02-three-maps/`. They belong to two synthetic studies. `t01` asks how the share of intervention feedback in a product-month relates to next-month retention. It has seven branches over 48 product-months. `v86` is a small example with three branches. Every product, account and comment in them is synthetic.

The app starts `ariadne serve`, which reads the runs and never changes them. It adds a derived run to the runs directory only when you authorize and run a proposal, as described in the next section. It keeps your selections in the workspace directory. The workspace must exist and must not be inside the runs directory or contain it.

The app interface is in Simplified Chinese. Walk through the runs in eight steps:

1. `科技树` (tech tree) lists the two studies, their branches and one run per branch, each with its target coefficient. The `base` branch of `t01` shows `x` at -0.345329896000 with N 48.
2. Click that coefficient. The coefficient panel lists all 48 product-months in the sample.
3. Click `08-2025-05`. The product-month panel shows the share 1/12, the numerator and denominator members, 28 member comments, 28 of 28 sources verified, 16 accounts and 12 distinct texts. It reports the independent-event count as unknown. One same-text group has 17 comments with `c00638` as its representative.
4. Click comment `c00650` in that group. The record panel shows the text and reports it as not counted. Under the `base` rule, only the first comment of each same-text group counts, and counting every comment would restore it. The panel marks its path back to the estimate as not participating.
5. Switch to `理论图` (theory map). The context bar keeps the study, branch, run, sample and time. The theory map highlights the edge from intervention feedback share to next-month retention. Switch to `流程图` (flow map). The flow map highlights the estimation step.
6. In the `interaction` branch, the target is the interaction term `x:nc` at 0.001072756326. From it, the theory map highlights only the moderation edge. The flow map offers four candidates and does not choose one for you.
7. In the `missing-key` branch, the export lacks comment `c00650`. The walk stops at the membership level and names the missing key. The product-month panel shows 27 of 28 sources verified and reports its account and text totals as unknown instead of short.
8. Select part of a comment's text, add it to a selection, write a note and click `保存选区` (save selection). The app writes the selection under `selections/` in the workspace. It is still there after you restart the app. `回到系数` (back to the coefficient) returns to the coefficient of the same run.

The desktop app's context bar uses `meniscus-glass`, licensed AGPL-3.0-only, and [`desktop/THIRD-PARTY.md`](desktop/THIRD-PARTY.md) lists the third-party notices.

## Derive a branch and compare runs

You can turn a question about the cleaning rules into a derived branch and compare the derived runs with the original. The workspace directory now also holds judgments, proposals, previews, authorizations, sweeps, adoptions and the dispatch ledger. Derived runs go to the runs directory next to the original runs. Existing runs are never changed. Start on the `base` branch of `t01` with the app running as in the previous section. No new install or command is needed for the walk:

1. Select the text of comments `c00638` and `c00650` in product-month `08-2025-05` and save the selection, as in step 8 of the previous section.
2. In `判断身份` (identity judgment), answer six questions about the selection. They cover duplicate capture, same account, same event, same phenomenon, original speaker and text source. Each answer is yes, no or undetermined and needs a basis. List the independent evidence still missing, then click `保存判断版本` (save judgment version). Saving again creates version 2 and keeps version 1 visible.
3. Create a proposal with scope `本组` (this group). It restores `08-2025-05` so that every comment of its same-text group counts. Fill in the name, purpose, researcher and reason, then click `建立提案` (create proposal). The proposal cites judgment version 2.
4. Click `生成预览` (generate preview). The preview shows 16 records entering and 0 leaving. Only one unit changes. The denominator of `08-2025-05` goes from 12 to 28. The estimation step `f-est` is marked as not rerun.
5. Tick the proposal and click `授权运行` (authorize run). The dialog lists each item once with its preview version and asks for a note. Click `再次确认授权` (confirm authorization again), then click `运行` (run). A proposal run without authorization is refused. The refusal is recorded and no run is added.
6. Create a second proposal with scope `整批` (whole batch) that changes the same-text rule from `text` to `all`. Preview, authorize and run it the same way.
7. Tick both derived runs, enter `08-2025-05` as the focus unit and `c00650` as the comment to trace, and click `生成对照表` (build contrast table).

   | Run | Participating comments | Focus share | Coefficient of `x` |
   | --- | ---: | ---: | ---: |
   | base | 576 | 1/12 (8.33%) | -0.345329896000 |
   | this group | 592 | 17/28 (60.71%) | -0.293375927104 |
   | whole batch | 980 | 17/28 (60.71%) | 0.563640801644 |

   The whole-batch row rises by 0.908970697644 and is marked `reversed`. The table states that the differences are not a causal effect of user behavior, and that the joint effect of restoring several groups was not tested. `重放核对` (replay check) rebuilds the table from the pinned runs and reports `重放通过` (replay passed).

8. Click `建立扫描` (create sweep) to restore each of the 48 product-months on its own. The sweep previews all 48 keys and runs nothing until it is authorized. Authorize it in one dialog and click `执行扫描` (run sweep). The summary reaches 48 of 48. In 42 of the 48 branches the product-month table changes. The coefficient of `x` ranges from -0.346606 to -0.217616, and no branch flips its sign. When the contrast table pins this sweep, the whole-batch row reports that none of the 48 single-group restorations flips the sign.
9. To adopt a run, pick it under the proposal and click `采纳` (adopt). The adoption checks that the global rules stay unchanged and that it opens up neither units outside the scope nor new batches. Each check reads `pass`.
10. A proposal with scope `整款产品` (whole product) that excludes product `08` runs on 44 product-months with 528 participating comments. The contrast table marks its sample as different and shows no difference for it.

Compute bounds for undetermined labels from the repository root:

```sh
./ariadne bounds -in examples/p03-bounds/t03.json
```

The command prints JSON for five synthetic cases (`independent`, `fixed-a`, `fixed-b`, `paired`, `exclusive`). For each case it reports the number of label assignments that satisfy the constraints and the smallest and largest difference between two groups in percentage points. For `independent`, that is 256 assignments and a difference from -20 to 60 points. The output states that assignment counts are not probabilities of each case, and that a shared account alone is no ground for giving two comments the same label. The app's `未定标签界限计算` (bounds for undetermined labels) panel does the same calculation.

## Contributing from a Mac

Use macOS, Go 1.27 or newer, Git, Make and Python 3.9 or newer. When the repository has a `go.mod`, `make ci` also runs `go build`, `go vet` and `go test`. When `desktop/` exists, `make ci` also needs Node.js and npm. It builds `ariadne`, then installs, typechecks, tests and builds the desktop app and runs its Electron tests. Run the setup command once in each clone to enable the repository's [pre-push hook](https://git-scm.com/docs/githooks#_pre_push).

```sh
make setup
make ci
```

Stage the files you intend to publish before running `make ci`. It checks a clean snapshot of the Git index. When you run `git push`, the hook checks each outgoing tip on your Mac. A failure stops the push. The checks themselves never publish anything.

Read the [local CI policy](docs/TASKBOOK.md#macos-ci) for the checks, supported environment and publication boundary.
