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

The [product task book](docs/TASKBOOK.md) describes the planned workbench. This initial repository contains the specification and local CI. The application is still to be built.

## Contributing from a Mac

Use macOS, Git, Make and Python 3.9 or newer. Run the setup command once in each clone to enable the repository's [pre-push hook](https://git-scm.com/docs/githooks#_pre_push).

```sh
make setup
make ci
```

Stage the files you intend to publish before running `make ci`. It checks a clean snapshot of the Git index. When you run `git push`, the hook checks each outgoing tip on your Mac. A failure stops the push. The checks themselves never publish anything.

Read the [local CI policy](docs/TASKBOOK.md#macos-ci) for the checks, supported environment and publication boundary.
