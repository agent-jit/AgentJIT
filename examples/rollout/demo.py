"""Compile four simulated sessions and check a skill without a model or cluster."""

import json
import os
from pathlib import Path
import shlex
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


def check_recovery(script, fail_on):
    """Act as the calling agent. Only this fixture knows which reads are safe."""
    with tempfile.TemporaryDirectory() as project:
        root = Path(project)
        (root / "bin").mkdir()
        for name in ("az", "kubectl"):
            tool = root / "bin" / name
            tool.write_text("""#!/bin/sh
set -eu
echo "$0 $*" >> calls
if [ "$1" = scale ]; then
    echo "$3" > desired
    if [ "$FAIL_ON" = scale ]; then
        echo 'Write response lost' >&2
        exit 44
    fi
elif [ "$1" = rollout ] && [ ! -f timed-out ]; then
    touch timed-out
    echo 'Error from server (ServerTimeout): HTTP 503' >&2
    exit 28
fi
""")
            tool.chmod(0o700)

        def run(argv):
            return subprocess.run(
                argv, cwd=root, stdin=subprocess.DEVNULL, capture_output=True,
                text=True, timeout=3, env={"PATH": os.defpath, "HOME": project, "FAIL_ON": fail_on},
            )

        result = run(["bash", script])
        calls = root / "calls"
        if fail_on == "scale":
            step, code, error = 2, 44, "Write response lost"
        else:
            step, code, error = 3, 28, "Error from server (ServerTimeout): HTTP 503"
        marker = f"[AgentJIT] failed_step={step} total=4 completed={step - 1} exit={code}"
        if result.returncode != code or result.stderr != f"{error}\n\n{marker}\n":
            raise SystemExit(f"Unexpected failure: {result}")
        if calls.read_text().splitlines() != commands[:step]:
            raise SystemExit("The script did not stop at the failing command.")
        print(result.stderr.rstrip())
        if fail_on == "scale":
            print("Write outcome uncertain. Returned to caller without retrying.")
            return

        if (root / "desired").read_text().strip() != "--replicas=4":
            raise SystemExit("Cannot confirm the requested scale.")
        # Use only the two known reads from this fixture. Never execute stderr.
        for command in commands[2:]:
            run(shlex.split(command)).check_returncode()
        if calls.read_text().splitlines() != commands[:3] + commands[2:]:
            raise SystemExit("Unexpected replay or missing operation.")
        print("Caller verified the scale and completed both reads. Scale ran once.")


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
    skill = Path(home, "skills", "bin-az-aks-get-credentials")
    script = skill / "scripts" / "bin-az-aks-get-credentials.sh"
    check_recovery(script, "rollout")
    check_recovery(script, "scale")
