"""Clean the synthetic study before running base R, or preview membership only."""

import subprocess
import sys

sys.dont_write_bytecode = True  # The execution area permits only declared outputs.
import clean


if __name__ == "__main__":
    parser = clean.parser()
    parser.add_argument("--interaction", action="store_true")
    args = parser.parse_args()
    clean.clean(args)
    if args.preview:
        print("preview")
        sys.exit(0)
    command = ["Rscript", "--vanilla", "scripts/estimate.R"]
    if args.interaction:
        command.append("--interaction")
    sys.exit(subprocess.run(command).returncode)
