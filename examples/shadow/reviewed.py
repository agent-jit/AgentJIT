#!/usr/bin/env python3
"""For trusted local cases only. Python -I is not a security sandbox."""
import hashlib
import json
import os
import subprocess
import sys
from pathlib import Path


def main():
    request = json.load(sys.stdin)
    code = request["source"].encode("utf-8")
    digest = hashlib.sha256(code).hexdigest()
    approved = os.environ.get("AJ_REVIEWED_SHA256", "").split()
    if (request["version"] != 1 or request["source_sha256"] != digest or digest not in approved
            or not Path(request["directory"]).is_absolute()):
        sys.exit("Unapproved source or invalid request")
    env = {"PATH": os.environ["PATH"], "LANG": "C.UTF-8"}
    subprocess.run([sys.executable, "-I", "-B", "-c", code.decode("utf-8")],
                   cwd=request["directory"], env=env, stdin=subprocess.DEVNULL,
                   check=True, timeout=25)


if __name__ == "__main__":
    main()
