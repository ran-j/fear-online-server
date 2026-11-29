#!/usr/bin/env python3
"""Notify connected players when the launcher starts serving a new manifest."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import xml.etree.ElementTree as ET


BASE_URL = "http://127.0.0.1:8080"
MANIFEST = "/LivePatch/ClientFear/steam_prerequisitelist.xml"
NOTICE = "A game update is ready. After your match, close F.E.A.R. Online and reopen the launcher to install the updated files."


def request(path, body=None):
    command = ["docker", "compose", "exec", "-T", "fear-service", "wget", "-qO-", "-T", "10"]
    if body is not None:
        command.extend(["--post-data", body])
    return subprocess.check_output([*command, BASE_URL + path], timeout=20)


def check_for_update(state):
    manifest = request(MANIFEST)
    root = ET.fromstring(manifest)
    if root.tag != "FileDataList" or root.find("Item") is None:
        raise ValueError("The launcher did not return its prerequisite list")

    revision = hashlib.sha256(manifest).hexdigest()
    if state.exists():
        if state.read_text(encoding="ascii").strip() == revision:
            return
        result = json.loads(request("/admin/notice", NOTICE))
        if not isinstance(result, dict) or not isinstance(result.get("sent"), int):
            raise ValueError("The notice endpoint did not confirm delivery")
        print(f"Announced client update {revision[:12]} to {result['sent']} connected player(s)")

    temporary = state.with_suffix(".tmp")
    temporary.write_text(revision + "\n", encoding="ascii")
    temporary.replace(state)


if __name__ == "__main__":
    try:
        check_for_update(Path(os.environ["STATE_DIRECTORY"]) / "manifest.sha256")
    except (OSError, subprocess.SubprocessError, ET.ParseError, ValueError) as error:
        sys.exit(f"Client update notice failed: {error}")
