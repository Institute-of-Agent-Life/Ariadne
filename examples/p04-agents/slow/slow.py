"""Two-stage synthetic process-group fixture. Children inherit their parent's pgid."""

import csv
import json
import math
import os
import signal
import statistics
import subprocess
import sys
import time


def main(stage, mode):
    if mode == "ignore_term":
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
    log = os.environ.get("ARIADNE_SLOW_LAUNCH_LOG")
    if log:
        record = dict(pid=os.getpid(), pgid=os.getpgrp(), stage=stage, mode=mode)
        with open(log, "ab", buffering=0) as stream:
            stream.write((json.dumps(record) + "\n").encode())
            os.fsync(stream.fileno())
    seconds = float(os.environ.get("ARIADNE_SLOW_SECONDS", "0.3" if mode == "normal" else "30"))
    if stage == "first":
        with open("data.csv") as source:
            sys.stdout.write(source.read())
            sys.stdout.flush()
    if stage.endswith("-child"):
        time.sleep(seconds)
    elif mode == "leader_exits" and stage == "first":
        time.sleep(min(0.15, seconds / 4))
    elif mode in ("children", "leader_exits"):
        subprocess.run([sys.executable, __file__, stage + "-child", mode],
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, check=True)
    else:
        time.sleep(seconds)

    if stage == "second":
        rows = list(csv.DictReader(sys.stdin))
        y = [float(row["y"]) for row in rows]
        with open("out/sample.csv", "x", newline="") as sample:
            writer = csv.writer(sample, lineterminator="\n")
            writer.writerow(["unit"])
            writer.writerows([row["unit"]] for row in rows)
        print("N=", len(y))
        print("term estimate se")
        print(f"mean {statistics.mean(y):g} {statistics.stdev(y) / math.sqrt(len(y)):g}")
        print("END MODEL")


if __name__ == "__main__":
    main(*sys.argv[1:])
