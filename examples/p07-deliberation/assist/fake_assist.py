"""Synthetic adapter. The harness binds frozen references in an isolated copy."""
import json
from pathlib import Path
import sys
import time

HERE = Path(__file__).resolve().parent


def respond(name, work, variant=None):
    script = json.loads((HERE/"scenarios.json").read_bytes())
    config = script["scenarios"][name]
    time.sleep(config["delay"])
    if config["exit"]:
        sys.exit(config["exit"])
    if variant=="code" and name=="fake-text":
        print(script["code"])
        return
    answers = json.loads((HERE.parent/"answers.json").read_bytes())
    answer = answers["discussion"][variant] if variant else answers["answers"][config["answer"]]
    body = json.dumps(answer,ensure_ascii=False)
    if config["delivery"]=="message":
        print(body)
    else:
        with (work/"out/judgment.json").open("x",encoding="utf8") as f:
            f.write(body+"\n")


if __name__=="__main__":
    respond(sys.argv[1],Path(sys.argv[2]),*sys.argv[3:])
