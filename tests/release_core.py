"""Exercise the packaged core through its private pipe in a disposable home.

The default run only tests local state. --pi also runs an installed Pi against
an isolated localhost fixture. No real model, desktop credentials or test
switch in the shipping executable are needed.
"""
import argparse
import collections
import contextlib
import hashlib
import http.server
import json
from pathlib import Path
import signal
import sqlite3
import subprocess
import tempfile
import threading


KEY = "only-in-this-test-process"
MODELS = ("model-a", "model-b", "model-review", "model-next")
POLICY = '(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))'


class Pipe:
    def __init__(self, process):
        self.process = process
        self.number = 0
        self.finished = set()

    def receive(self):
        line = self.process.stdout.readline()
        assert line, "core exited without a response"
        assert KEY not in line
        packet = json.loads(line)
        assert not packet.get("error"), "unexpected request failure"
        event = packet.get("event", {})
        assert event.get("kind") != "error", "unexpected background failure"
        if event.get("kind") == "reply":
            reply = event["reply"]
            assert not {"nativeID", "nativeVersion", "nativeModel"}.intersection(reply)
            assert reply["status"] in ("done", "running"), "unexpected incomplete reply"
            if reply["status"] == "done":
                self.finished.add(reply["id"])
        return packet

    def call(self, method, **params):
        self.number += 1
        token = f"view-package-{self.number}"
        packet = dict(id=token, method=method, params=params)
        self.process.stdin.write(json.dumps(packet) + "\n")
        self.process.stdin.flush()
        while True:
            reply = self.receive()
            assert reply.get("event", {}).get("kind") != "fatal"
            if reply.get("id") == token:
                return reply["result"]

    def complete(self, expected):
        while True:
            event = self.receive().get("event", {})
            assert event.get("kind") != "fatal"
            if event.get("kind") == "changed" and len(self.finished) == expected:
                return


@contextlib.contextmanager
def start(exe, home, *, loopback=False):
    cmd = [str(exe)]
    if loopback:
        cmd = ["/usr/bin/sandbox-exec", "-p", POLICY, *cmd]
    env = dict(HOME=str(home), TMPDIR=str(home), LANG="en_US.UTF-8", PATH="/usr/bin:/bin")
    with subprocess.Popen(cmd, cwd=home, env=env, text=True, encoding="utf-8",
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL) as proc:
        try:
            yield Pipe(proc)
        finally:
            proc.stdin.close()
            try:
                code = proc.wait(timeout=6)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise
            assert code == 0, "unclean shutdown"


def state_file(home):
    return home / "Library/Application Support/FewPeers/workspace.sqlite"


def state_text(home):
    with contextlib.closing(sqlite3.connect(state_file(home).as_uri() + "?mode=ro", uri=True)) as db:
        format_version, revision, data, digest = db.execute(
            "SELECT format, revision, data, digest FROM workspace WHERE singleton=1"
        ).fetchone()
        assert format_version == 2 and hashlib.sha256(data).digest() == digest
        assert json.loads(data)["revision"] == revision
        return data.decode("utf-8")


def check_storage(exe, home):
    path = state_file(home)
    with start(exe, home) as app:
        initial = app.call("snapshot")["workspace"]
        assert initial == json.loads(state_text(home))
        assert initial["revision"] == 1
        assert len(initial["projects"]) == 1 and initial["projects"][0]["name"] == "我的空间"
        assert initial["chats"] == initial["cards"] == []
        app.call("key.set", route="glm", key=KEY, remembered=False)
        app.call("target.save", target=dict(route="glm", model="test-model"), makeDefault=True)
        assert app.call("snapshot")["connections"]["glm"] == dict(available=True, remembered=False)
        saved = path.read_bytes()
        assert KEY.encode() not in saved and path.stat().st_mode & 0o077 == 0
        with start(exe, home) as duplicate:
            blocked = duplicate.receive()
            assert blocked["event"]["kind"] == "fatal" and str(home) not in str(blocked)
        assert path.read_bytes() == saved
    with start(exe, home) as app:
        reopened = app.call("snapshot")
        assert reopened["workspace"]["default"]["route"] == "glm"
        for route in ("deepseek", "glm", "gemini"):
            assert not reopened["connections"][route]["available"]
    assert KEY not in state_text(home)
    with contextlib.closing(sqlite3.connect(path.as_uri() + "?mode=rw", uri=True)) as db, db:
        db.execute("ALTER TABLE workspace ADD COLUMN legacy TEXT NOT NULL DEFAULT ''")
        db.execute("UPDATE workspace SET format=1")
    unsupported = path.read_bytes()
    for data in [unsupported, b"", b"incomplete{", b'{"version":141,"chats":[]}',
                 b'{"version":1,"chats":[],"cards":[],"projects":[]}']:
        path.write_bytes(data)
        with start(exe, home) as app:
            assert app.receive()["event"]["kind"] == "fatal"
        assert path.read_bytes() == data
    assert not path.with_name("workspace.pre-0.3.sqlite").exists()

    prior = path.with_suffix(".json")
    json_only = json.dumps(dict(version=1, revision=9, chats=[], cards=[],
                                projects=[dict(id="other", name="JSON-only project")])).encode()
    for data in (b"incomplete{", json_only):
        path.unlink()
        prior.write_bytes(data)
        with start(exe, home) as app:
            current = app.call("snapshot")
            workspace = current["workspace"]
            assert workspace["revision"] == 1 and len(workspace["projects"]) == 1
            assert workspace["projects"][0]["id"] != "other"
            assert "legacyChanged" not in current
        assert prior.read_bytes() == data and path.is_file()
    print("PASS core storage: exclusive lock, private file, temporary key, defaults, current SQLite, and untouched rejected files")


class Model(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def do_POST(self):
        assert self.path == "/v1/chat/completions"
        size = int(self.headers["Content-Length"])
        assert 0 < size < 2_000_000
        data = json.loads(self.rfile.read(size))
        model = data["model"]
        assert model in MODELS
        with self.server.lock:
            records = self.server.received[model]
            records.append(json.dumps(data["messages"], ensure_ascii=False))
            text = f"ANSWER-{model}-{len(records)}"
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for delta, finish in [({"role": "assistant", "content": text}, None), ({}, "stop")]:
            choice = dict(index=0, delta=delta, finish_reason=finish)
            item = dict(id="fixture", object="chat.completion.chunk", model=model, created=1, choices=[choice])
            self.wfile.write(("data: " + json.dumps(item) + "\n\n").encode())
        self.wfile.write(b"data: [DONE]\n\n")


def check_messages(received):
    assert {key: len(value) for key, value in received.items()} == dict(zip(MODELS, [2, 2, 1, 1]))
    for index in range(2):
        first, second = received[MODELS[index]]
        for prompt in [first, second]:
            assert "相同的预算表" in prompt and "策划周末活动" in prompt
            assert "ANSWER-" + MODELS[1 - index] not in prompt
            assert "ANSWER-model-review" not in prompt and "按费用评审" not in prompt
        assert "ANSWER-" not in first
        assert f"ANSWER-{MODELS[index]}-1" in second and "补充场地" in second
    review = received[MODELS[2]][0]
    assert all(v in review for v in ("ANSWER-model-a-1", "ANSWER-model-b-1", "按费用评审", "相同的预算表"))
    handoff = received[MODELS[3]][0]
    assert "ANSWER-model-a-1" in handoff and "接着完善" in handoff
    assert all(v not in handoff for v in ("ANSWER-model-b", "ANSWER-model-review", "相同的预算表", "补充场地"))


def exercise_pi(exe, home, port):
    profile = home / ".pi/agent"
    profile.mkdir(parents=True)
    project = home / "project"
    project.mkdir()
    fixture = dict(api="openai-completions", baseUrl=f"http://127.0.0.1:{port}/v1",
                   apiKey=KEY, models=[dict(id=model) for model in MODELS])
    settings = dict(defaultProvider="fixture", defaultModel=MODELS[0], retry=dict(enabled=False))
    (profile / "models.json").write_text(json.dumps({"providers": {"fixture": fixture}}))
    (profile / "settings.json").write_text(json.dumps(settings))
    targets = [dict(route="pi", model="fixture/" + model) for model in MODELS]

    with start(exe, home, loopback=True) as app:
        assert app.call("snapshot")["connections"]["pi"]["available"], "requires a system install of Pi"
        project_id = app.call("project.save", name="测试筹备组", folder=str(project))["id"]
        app.call("project.select", projectID=project_id)
        chat = app.call("chat.send", projectID=project_id, prompt="策划周末活动", targets=targets[:2],
                        files=[dict(name="材料.txt", text="相同的预算表")],
                        review=dict(target=targets[2], criteria="按费用评审"))["id"]
        app.complete(3)
        app.call("card.save", projectID=project_id, chatID=chat, title="预订场地", stage="doing")
    with start(exe, home, loopback=True) as app:
        snapshot = app.call("snapshot")["workspace"]
        assert snapshot["activeProject"] == project_id and snapshot["cards"][0]["chatID"] == chat
        assert snapshot["chats"][0]["turns"][0]["judge"]["text"] == "ANSWER-model-review-1"
        app.call("chat.send", projectID=project_id, chatID=chat, prompt="补充场地", targets=targets[:2])
        app.complete(2)
        hand = app.call("chat.send", projectID=project_id, sourceID=chat, context="ANSWER-model-a-1",
                        prompt="接着完善", targets=targets[3:])["id"]
        assert hand != chat
        app.complete(3)
    with start(exe, home, loopback=True) as app:
        snapshot = app.call("snapshot")["workspace"]
        assert len(snapshot["chats"]) == 2 and snapshot["chats"][1]["sourceID"] == chat
        assert not any(key in json.dumps(snapshot) for key in ("nativeID", "nativeVersion", "nativeModel"))
    disk = state_text(home)
    assert KEY not in disk
    turns = json.loads(disk)["chats"][0]["turns"]
    assert len({r["nativeID"] for r in turns[0]["replies"] + [turns[0]["judge"]]}) == 3
    assert [r["nativeID"] for r in turns[0]["replies"]] == [r["nativeID"] for r in turns[1]["replies"]]


def check_pi(exe, home):
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model) as server:
        server.lock = threading.Lock()
        server.received = collections.defaultdict(list)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            exercise_pi(exe, home, server.server_port)
        finally:
            server.shutdown()
            worker.join()
        check_messages(server.received)
    print("PASS packaged collaboration: 3 launches, 6 Pi processes, isolated follow-ups, review and handoff")


def timeout(*_args):
    raise TimeoutError("packaged core smoke test timed out")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run this check without disabling assertions")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle", type=Path)
    parser.add_argument("--pi", action="store_true", help="Also exercise local Pi with a loopback provider")
    args = parser.parse_args()
    executable = (args.bundle / "Contents/MacOS/FewPeersCore").resolve(strict=True)
    signal.signal(signal.SIGALRM, timeout)
    signal.alarm(75)
    with tempfile.TemporaryDirectory() as temp:
        check_storage(executable, Path(temp).resolve())
    if args.pi:
        with tempfile.TemporaryDirectory() as temp:
            check_pi(executable, Path(temp).resolve())
