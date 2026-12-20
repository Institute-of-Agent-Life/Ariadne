"""Run the local gate on the staged tree or one object supplied by Git."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def main():
    if sys.platform != "darwin":
        sys.exit("Ariadne CI requires a local Mac.")
    if len(sys.argv) > 2:
        sys.exit("Usage: python3 ci/macos.py [object-id]")

    os.chdir(Path(__file__).resolve().parents[1])
    if len(sys.argv) == 2:
        tree = git("rev-parse", "--verify", "--end-of-options", sys.argv[1] + "^{tree}")
    else:
        tree = git("write-tree")

    print(f"macOS local CI | tree {tree}", flush=True)
    # Use a separate index so an unstaged fix cannot mask a broken outgoing commit.
    with tempfile.TemporaryDirectory(prefix="ariadne-ci-") as tmp:
        root = Path(tmp) / "source"
        root.mkdir()
        env = dict(os.environ, GIT_INDEX_FILE=str(Path(tmp) / "index"))
        subprocess.run(["git", "read-tree", tree], env=env, check=True)
        subprocess.run(
            ["git", "checkout-index", "--all", f"--prefix={root}/"], env=env, check=True
        )
        subprocess.run([sys.executable, "-I", "ci/checks.py"], cwd=root, check=True)
    print(f"PASS | macOS local CI | {tree}")


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as error:
        sys.exit(error.returncode)
