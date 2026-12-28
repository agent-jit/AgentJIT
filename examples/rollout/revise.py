"""A deterministic stand-in for a coding agent. Edit only the supplied copy."""

import json
from pathlib import Path
import sys

request = json.load(sys.stdin)
root = Path(request["dir"])
script = root / "scripts" / "bin-az-aks-get-credentials.sh"
text = script.read_text()
feedback = request["previous"]["feedback"]
if "replica argument" in feedback:
    text = text.replace("--replicas=4", '--replicas="${1-4}"')
    with (root / "SKILL.md").open("a") as stream:
        stream.write("\nThe Bash script takes an optional positive replica count (default 4).\n")
elif "invalid input" in feedback:
    guard = '[[ $# -le 1 && ${1-4} =~ ^[1-9][0-9]*$ ]] || exit 2\n'
    text = text.replace("# Step 1", guard + "# Step 1")
script.write_text(text)
