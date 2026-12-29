"""Drive real CLI processes with synthetic hooks. No model or network calls."""

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

AJ = Path(sys.argv[1]).resolve()
MAIN = """from helper import convert
from pathlib import Path
Path('answer').write_text(convert(Path('input').read_text()))
"""
HELPER = 'def convert(value):\n    return "OLD"\n'


def demo(root):
    work = root / "project"
    work.mkdir()
    adapter = root / "checker"
    shutil.copyfile(Path(__file__).with_name("check.py"), adapter)
    adapter.chmod(0o700)
    home = root / "home"
    env = dict(HOME=str(home), AJ_HOME=str(home / ".aj"),
               PATH=os.environ["PATH"], AJ_REPLAY=str(adapter))

    def call(*args, event=None, fail=False):
        proc = subprocess.run(
            [AJ, *args], cwd=work, env=env, text=True, capture_output=True,
            input=json.dumps(event) if event else "", timeout=30,
        )
        assert (proc.returncode != 0) == fail, proc.stdout + proc.stderr
        return proc.stderr

    def hook(kind="SessionEnd", **fields):
        return call("ingest", event=dict(
            session_id=sid, cwd=str(work), hook_event_name=kind, **fields))

    def success(tool, **data):
        hook("PostToolUse", tool_name=tool, tool_input=data, tool_response="OK")

    call("init", "--local")
    hooks = json.loads((work / ".claude/settings.json").read_text())["hooks"]
    assert not hooks["PostToolUse"][0]["hooks"][0].get("async")
    for i in range(3):
        sid = f"seed-{i}"
        (work / "input").write_text("old")
        for file, src in [("work.py", MAIN), ("helper.py", HELPER)]:
            (work / file).write_text(src)
            success("Write", file_path=str(work / file), content=src)
        for cmd in ["python3 work.py", "test -s answer"]:
            subprocess.run(cmd.split(), cwd=work, env=env, check=True)
            success("Bash", command=cmd)
        hook()
    call("compile")
    skill, = (home / ".aj/skills").iterdir()
    helper = skill / "program/helper.py"
    assert helper.read_text() == HELPER
    for sid, change in [("regression", '"NEW"'), ("fix", "value.upper()")]:
        shutil.rmtree(work)
        work.mkdir()
        (work / "input").write_text("new")
        err = call("run", skill.name, fail=True)
        assert "repair=" in err and "exit=0 check=false" in err, err
        hook("PostToolUseFailure", tool_name="Bash",
             tool_input={"command": "aj run " + skill.name}, error=err)

        # Stand in for the original coding agent making one tested edit.
        for file in ["work.py", "helper.py"]:
            src = (skill / "program" / file).read_text()
            (work / file).write_text(src)
            success("Write", file_path=file, content=src)
        fixed = HELPER.replace('"OLD"', change)
        (work / "helper.py").write_text(fixed)
        success("Edit", file_path="helper.py", old_string='"OLD"', new_string=change)
        subprocess.run(["python3", "work.py"], cwd=work, env=env, check=True)
        assert (work / "answer").read_text() == "NEW"
        success("Bash", command="python3 work.py")
        print(hook().strip())
        assert helper.read_text() == (HELPER if sid == "regression" else fixed)

    # Copy only the installed skill, then drop the adapter and all old state.
    del env["AJ_REPLAY"]
    for case in ["new", "old"]:
        work = root / ("clean-" + case)
        work.mkdir()
        env["HOME"] = str(root / ("home-" + case))
        env["AJ_HOME"] = str(Path(env["HOME"]) / ".aj")
        shutil.copytree(skill, Path(env["AJ_HOME"]) / "skills" / skill.name)
        (work / "input").write_text(case)
        call("run", skill.name)
        assert (work / "answer").read_text() == case.upper()
        assert not list(work.glob("*.py"))
        print(f"Clean replay passed for {case!r}")


with tempfile.TemporaryDirectory(prefix="aj demo ") as tmp:
    demo(Path(tmp).resolve())
