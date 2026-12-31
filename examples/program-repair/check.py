#!/usr/bin/env python3
"""AJ_REPLAY example for the trusted, offline two-input demo only."""

import json
import subprocess
import sys
from pathlib import Path

request = json.load(sys.stdin)
assert request["version"] == 1
work = Path(request["workdir"])
if request["op"] == "check":
    case = (work / "input").read_text()
    code = request["exit"]
else:
    assert request["op"] == "replay" and not list(work.iterdir())
    case = request["case"]
    (work / "input").write_text(case)
    script = Path(request["dir"]) / "scripts" / (request["skill"] + ".sh")
    code = subprocess.run(
        ["bash", script], cwd=work, stdout=sys.stderr, timeout=10
    ).returncode

answer = work / "answer"
ok = code == 0 and answer.exists() and answer.read_text() == case.upper()
reply = {"case": case, "pass": ok}
if request["op"] == "check" and not ok:
    reply["regressions"] = ["old"]
print(json.dumps(reply))
