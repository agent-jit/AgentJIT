"""Check the bundled, trusted Bash example against local test doubles only."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def check(script, args, expected):
    with tempfile.TemporaryDirectory() as tmp:
        tools = Path(tmp, "bin")
        tools.mkdir()
        for tool in ("az", "kubectl"):
            path = tools / tool
            path.write_text(f'#!/bin/sh\necho "{tool} $*" >> ops.log\n')
            path.chmod(0o700)
        proc = subprocess.run(
            ["bash", script, *args], cwd=tmp, timeout=3, capture_output=True,
            env={"HOME": tmp, "PATH": os.defpath},
        )
        log = Path(tmp, "ops.log")
        calls = log.read_text().splitlines() if log.exists() else []
        if expected is None:
            return proc.returncode != 0 and not calls
        return proc.returncode == 0 and calls == [
            "az aks get-credentials --name prod --resource-group rg",
            f"kubectl scale deployment/web --replicas={expected}",
            "kubectl rollout status deployment/web",
            "kubectl get pods -o wide",
        ]


request = json.load(sys.stdin)
script = Path(request["dir"], "scripts", "bin-az-aks-get-credentials.sh")
cases = (
    [([], 4), (["6"], 6), (["0"], None)]
    if request["phase"] == "development"
    else [(["17"], 17), (["-2"], None), (["5", "6"], None)]
)
results = [check(script, args, count) for args, count in cases]
feedback = "All checks passed."
if not all(results):
    feedback = "Check the replica argument." if not results[1] else "Reject invalid input before any calls."
print(json.dumps({"pass": all(results), "score": sum(results), "feedback": feedback}))
