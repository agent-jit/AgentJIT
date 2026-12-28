"""Compile four simulated sessions and check a skill without a model or cluster."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

here = Path(__file__).resolve().parent
binary = Path(sys.argv[1]).resolve()
commands = [
    "./bin/az aks get-credentials --name prod --resource-group rg",
    "./bin/kubectl scale deployment/web --replicas=4",
    "./bin/kubectl rollout status deployment/web",
    "./bin/kubectl get pods -o wide",
]

with tempfile.TemporaryDirectory() as home:
    logs = Path(home, "logs", "2026-07-01")
    logs.mkdir(parents=True)
    for session in range(4):
        sid = f"rollout-{session}"
        with (logs / f"{sid}.jsonl").open("w") as stream:
            for i, command in enumerate(commands):
                event = {
                    "timestamp": f"2026-07-01T10:0{session}:0{i}Z",
                    "session_id": sid,
                    "event_type": "post_tool_use",
                    "tool_name": "Bash",
                    "tool_input": {"command": command},
                    "working_directory": home,
                }
                print(json.dumps(event), file=stream)
    # Fail loudly if the deterministic example ever tries to spend model calls.
    guard = Path(home, "claude")
    guard.write_text("#!/bin/sh\nexit 1\n")
    guard.chmod(0o700)
    env = dict(os.environ, HOME=home, AJ_HOME=home, PATH=home + os.pathsep + os.environ["PATH"])
    subprocess.run([binary, "compile"], env=env, check=True)
    out = subprocess.check_output(
        [binary, "compile", "--search", here / "search.json", "--apply"], env=env
    )
    report = json.loads(out)
    for candidate in report["attempts"]:
        v = candidate["development"]
        print(f'Candidate {candidate["id"]} passed {int(v["score"])}/3. {v["feedback"]}')
    print(f'Held-out cases passed {int(report["holdout"]["score"])}/3')
    if not report["applied"] or report["selected"] != 3 or report["claude_calls"]:
        raise SystemExit("Unexpected selection")
    print("Installed candidate 3 in the temporary home.")
