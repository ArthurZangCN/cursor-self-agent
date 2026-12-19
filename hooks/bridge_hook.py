#!/usr/bin/env python3
"""Cursor hook: forward the event to the local bridge node and return quickly."""

import json
import os
import sys
import urllib.request

raw = sys.stdin.buffer.read()
port = os.environ.get("BRIDGE_HOOK_PORT", "8791")
url = "http://127.0.0.1:%s/hook" % port
event = ""
try:
    event = json.loads(raw).get("hook_event_name") or ""
except Exception:
    event = ""

body = b"{}"
try:
    req = urllib.request.Request(
        url, data=raw, headers={"Content-Type": "application/json"}
    )
    with urllib.request.urlopen(req, timeout=1.5) as resp:
        body = resp.read() or b"{}"
except Exception:
    body = b"{}"

forward = event in (
    "stop",
    "subagentStop",
    "preToolUse",
    "postToolUse",
    "postToolUseFailure",
    "afterAgentThought",
)
if forward and body.strip() and body.strip() != b"{}":
    sys.stdout.buffer.write(body)
else:
    sys.stdout.write("{}")
