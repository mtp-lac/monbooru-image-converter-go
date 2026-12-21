#!/usr/bin/env python3
"""Run package white-box tests stored under tests/unit with a Go overlay."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parents[1]
TEST_DIR = ROOT / "tests" / "unit"


def main():
    overlay = {
        str(ROOT / path.name): str(path.resolve())
        for path in sorted(TEST_DIR.glob("*_test.go"))
    }
    if not overlay:
        raise SystemExit(f"no Go test files found in {TEST_DIR}")

    with tempfile.TemporaryDirectory(prefix="image-converter-tests-") as temp:
        overlay_path = Path(temp) / "overlay.json"
        overlay_path.write_text(json.dumps({"Replace": overlay}), encoding="utf-8")
        env = os.environ.copy()
        go = env.get("GO") or shutil.which("go") or shutil.which("go.exe")
        if go is None:
            raise SystemExit("go was not found; set GO or add Go to PATH")
        command = [go, "test", f"-overlay={overlay_path}", "."]
        raise SystemExit(subprocess.run(command, cwd=ROOT, env=env).returncode)


if __name__ == "__main__":
    main()
