#!/usr/bin/env python3
"""Exercise the CLI offline with fixed generator responses and real counterexamples."""
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

SOLVER = """from pathlib import Path
x = int(Path("input").read_text())
Path("out.json").write_text(str(2 * abs(x)))
"""
INITIAL = """import json
value = json.load(open("out.json"))
print(json.dumps({"verdict": "pass" if value % 2 == 0 else "fail"}))"""
REVISED = """import json
x = int(open("input").read())
value = json.load(open("out.json"))
print(json.dumps({"verdict": "pass" if value == x * 2 else "fail", "reason": "private diagnostic"}))"""


# This evaluator shares the solver's sign bug. The alternate uses the inverse operation.
MIRROR = REVISED.replace("x * 2", "abs(x) * 2")
INVERSE = REVISED.replace("value == x * 2", "value - x == x")


def evaluate(request, directory):
    code = request["source"]
    # This fixture only runs the two known literals above. Never trust a
    # source hash supplied by the same party as the proposed program.
    if (request["version"] != 1 or code not in (INITIAL, REVISED)
            or hashlib.sha256(code.encode()).hexdigest() != request["source_sha256"]):
        raise ValueError("unapproved evaluator")
    return subprocess.check_output(
        [sys.executable, "-I", "-B", "-c", code], cwd=directory, text=True, timeout=5,
    )


def adapter(role):
    if role == "generate":
        prompt = sys.stdin.read()
        assert "Double the input" in prompt
        print(REVISED if "accepted a shifted result" in prompt else INITIAL)
        return
    request = json.load(sys.stdin)
    if role == "challenge":
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(request["examples"][0])
            shutil.copyfile(src / "input", Path(tmp) / "input")
            output = request["rules"]["output"]
            wrong = json.loads((src / output).read_text()) + 2
            (Path(tmp) / output).write_text(json.dumps(wrong))
            assert json.loads(evaluate(request, tmp))["verdict"] == "pass"
            print("Checker accepted a shifted result. Compare with twice the input.")
    elif role == "replay":
        assert request["op"] == "check"
        print(json.dumps({"pass": True}))


def demo(aj, root):
    work = root / "project"
    home = root / "home"
    work.mkdir()
    env = dict(HOME=str(home), AJ_HOME=str(home / ".aj"), PATH=os.environ["PATH"])
    for role in ["generate", "challenge", "replay"]:
        shutil.copyfile(__file__, root / role)
        (root / role).chmod(0o700)

    def call(*args, event=None, source="", fail=False):
        result = subprocess.run(
            [aj, *args], cwd=work, env=env, text=True, capture_output=True,
            input=json.dumps(event) if event else source, timeout=30,
        )
        assert (result.returncode != 0) == fail, result.stdout + result.stderr
        return result.stdout

    call("init", "--local")
    examples = []
    for i in range(1, 4):
        def hook(kind="SessionEnd", **extra):
            call("ingest", event=dict(session_id=f"seed-{i}", cwd=str(work),
                                      hook_event_name=kind, **extra))

        (work / "input").write_text(str(i))
        (work / "work.py").write_text(SOLVER)
        hook("PostToolUse", tool_name="Write", tool_response="OK",
             tool_input=dict(file_path=str(work / "work.py"), content=SOLVER))
        for cmd in ["python3 work.py", "test -s out.json"]:
            subprocess.run(cmd.split(), cwd=work, env=env, check=True)
            hook("PostToolUse", tool_name="Bash", tool_input=dict(command=cmd), tool_response="OK")
        hook()
        case = root / str(i)
        case.mkdir()
        (case / "request.md").write_text("Double the input.")
        for path in ["input", "out.json"]:
            shutil.copyfile(work / path, case / path)
        examples.extend(["--example", case])

    call("compile")
    aj_home = home / ".aj"
    skill, = (aj_home / "skills").iterdir()
    build = ["evaluator", "build", skill.name, *examples, "--generator", root / "generate"]
    call(*build, "--challenger", root / "challenge")
    profile, = (aj_home / "evaluators").glob("*/*/profile.json")
    saved = profile.read_bytes()
    call(*build, "--challenger", root / "missing", fail=True)
    assert profile.read_bytes() == saved

    (work / "work.py").unlink()
    (work / "input").write_text("-8")
    call("run", skill.name)
    log = profile.with_name("shadow.jsonl")
    assert json.loads(log.read_text())["challenged"]["verdict"] == "unknown"
    runner = root / "runner"
    shutil.copyfile(Path(__file__).with_name("reviewed.py"), runner)
    runner.chmod(0o700)
    env["AJ_SHADOW_RUNNER"] = str(runner)
    denied = json.loads(call("evaluator", "check", skill.name))
    assert denied["generated"]["verdict"] == denied["challenged"]["verdict"] == "unknown"
    env["AJ_REVIEWED_SHA256"] = " ".join(
        hashlib.sha256(x.encode()).hexdigest() for x in (INITIAL, REVISED)
    )
    env["AJ_REPLAY"] = str(root / "replay")
    call("run", skill.name)  # Trusted replay accepts. A shadow failure cannot veto it.
    del env["AJ_REPLAY"]
    call("run", skill.name)
    report = json.loads(call("evaluator", "check", skill.name))
    labels = [report[k]["verdict"] for k in ("exit_only", "inferred", "generated", "challenged")]
    print("Input -8 gave", (work / "out.json").read_text(), "with A/B/C/D", labels)
    assert labels == ["pass", "pass", "pass", "fail"]
    assert "private diagnostic" not in log.read_text()
    assert not (aj_home / "repairs").exists()
    # Attach a checker without showing it the faulty implementation.
    build_stdin = ["evaluator", "build", skill.name, *examples, "--stdin"]
    call(*build_stdin, source=MIRROR)
    call(*build_stdin, "--independent", source=INVERSE)
    env["AJ_REVIEWED_SHA256"] = " ".join(
        hashlib.sha256(x.encode()).hexdigest() for x in (MIRROR, INVERSE)
    )
    before = json.loads(call("evaluator", "check", skill.name))
    assert before["generated"]["verdict"] == "pass"
    assert before["independent"]["verdict"] == "fail"
    assert before["calibrated"]["verdict"] == "unknown"
    groups = []
    for x in [-1, -2, -3]:
        group = {}
        for label, value in [("valid", x + x), ("invalid", abs(x + x))]:
            case = root / f"{label}{x}"
            case.mkdir()
            (case / "input").write_text(str(x))
            (case / "out.json").write_text(str(value))
            group[label] = [case.name]
        groups.append(group)
    manifest = root / "cases.json"
    manifest.write_text(json.dumps({"inputs": ["input"], "groups": groups}))
    stats = json.loads(call("evaluator", "calibrate", skill.name, manifest))
    assert stats["corrected_miss_groups"] == stats["corrected_alarm_groups"] == 3
    assert stats["status"] == "shadow"
    call("run", skill.name)
    observed = json.loads(log.read_text().splitlines()[-1])
    assert observed["generated"]["verdict"] == "pass"
    assert observed["calibrated"]["verdict"] == "fail"
    assert "private diagnostic" not in log.read_text()
    assert not (aj_home / "repairs").exists()
    print("Inverse check caught the shared sign error. The program still exited zero.")
    (work / "input").unlink()
    call("run", skill.name, fail=True)
    lines = log.read_text().splitlines()
    assert len(lines) == 5 and json.loads(lines[-1])["exit"] != 0
    with (skill / "SKILL.md").open("a") as doc:
        doc.write("\n")
    call("evaluator", "check", skill.name, fail=True)
    (work / "input").write_text("2")
    call("run", skill.name)
    assert lines == log.read_text().splitlines()
    print("Original exit, replay decision and installed program preserved.")


if __name__ == "__main__":
    if Path(__file__).name != "demo.py":
        adapter(Path(__file__).name)
    else:
        with tempfile.TemporaryDirectory(prefix="aj shadow ") as tmp:
            demo(Path(sys.argv[1]).resolve(), Path(tmp).resolve())
