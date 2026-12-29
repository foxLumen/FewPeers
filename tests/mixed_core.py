"""Exercise the FewPeers agent on two APIs alongside Pi, with a third API as judge.

A temporary Go overlay changes only the three endpoint strings. The test
executable, Pi profile, model responses and workspace stay in a temporary directory.
Keys and material are synthetic. Known model IDs exercise explicit effort choices. Only loopback connections are permitted.
"""

from pathlib import Path
import collections
import http.server
import json
import signal
import subprocess
import sys
import tempfile
import threading

# Python -I omits the script directory from the module search path.
sys.path.insert(0, str(Path(__file__).resolve().parent))
from release_core import start, state_text, KEY, timeout

endpoints = {
    "deepseek": "https://api.deepseek.com/chat/completions",
    "glm": "https://open.bigmodel.cn/api/paas/v4/chat/completions",
    "gemini": "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions",
}
candidates = ("deepseek", "glm", "pi")
models = dict(deepseek="deepseek-v4-flash", glm="glm-5.2", pi="demo-pi", gemini="demo-gemini")
question = "请分别制作费用清单，本次活动代号为纸船"
material = "活动安排：30 人，材料每人 30 元，场地 600 元。内部附注-P7X"
criteria = "检查每份开支与文档。评审要求-Q9Z"
follow_up = "请补充一项风险-M8K"
keys = {r: KEY + "-" + r for r in (*candidates, "gemini")}


def answer(route):
    return "独立结果-" + {"deepseek": "南桥", "glm": "西岸", "pi": "云帆"}[route]


def document(route):
    return "清单正文-" + {"deepseek": "南桥", "glm": "西岸"}[route] + " 合计1500元"


def respond(route, step, body, barrier):
    """Check the inputs *received by each provider* before sending the next chunk."""
    prompt = json.dumps(body["messages"], ensure_ascii=False)

    def tool(name, args):
        call = dict(
            index=0,
            id="read-" + str(step),
            type="function",
            function=dict(name=name, arguments=json.dumps(args, ensure_ascii=False)),
        )
        if route == "gemini":
            call["extra_content"] = dict(google=dict(thought_signature="local-continuation"))
        return dict(tool_calls=[call]), "tool_calls"

    assert body["stream"] is True
    for term in keys.values():
        assert term not in prompt
    if route == "gemini":
        assert body["model"] == models[route] and "thinking" not in body and "reasoning_effort" not in body
        assert body["stream_options"] == dict(include_usage=True)
        if step == 3:
            # A separate handoff to the same model as the judge.
            assert (
                document("deepseek") in prompt
                and "志愿者邀请函" in prompt
                and material not in prompt
                and "local-continuation" not in prompt
            )
            assert all(
                v not in prompt
                for v in [document("glm"), criteria, question, "采用乙方案", follow_up]
                + [answer(r) for r in candidates]
            )
            return dict(content="已根据所选清单起草邀请函"), "stop"
        assert all(
            v in prompt
            for v in [
                criteria,
                "候选 A",
                "候选 B",
                "候选 C",
                question,
                document("glm"),
                document("deepseek"),
                "安排.txt",
            ]
            + [answer(r) for r in candidates]
        )
        assert all(models[r] not in prompt for r in candidates)
        if step == 1:
            return tool("read_material", dict(index=1))
        assert step == 2 and material in prompt and "local-continuation" in prompt
        return dict(content="采用乙方案"), "stop"
    assert route in candidates and body["model"] == models[route]
    assert (
        question in prompt
        and criteria not in prompt
        and "采用乙方案" not in prompt
        and "local-continuation" not in prompt
    )
    for other in candidates:
        if route == other:
            continue
        assert answer(other) not in prompt
        if other != "pi":
            assert document(other) not in prompt
    if step == 1:
        # No candidate may finish until the other two have started.
        assert answer(route) not in prompt
        barrier.wait(timeout=12)
    if route == "pi":
        assert material in prompt
        if step == 1:
            return dict(content=answer(route)), "stop"
        assert step == 2 and follow_up in prompt and answer(route) in prompt
        return dict(content="补充完成-pi"), "stop"
    assert body["thinking"] == dict(type="disabled")
    assert ("stream_options" in body) == (route == "deepseek")
    if step == 1:
        assert "安排.txt" in prompt and material not in prompt
        return (
            tool("read_material", dict(index=1))
            if route == "deepseek"
            else tool("search_materials", dict(query="场地"))
        )
    assert material in prompt
    if step == 2:
        return tool("calculate", dict(expression="30*30+600"))
    if step == 3:
        assert body["messages"][-1]["content"] == "1500"
        return tool("create_document", dict(name="费用清单.md", text=document(route)))
    if step == 4:
        assert "文档已生成" in body["messages"][-1]["content"]
        return dict(content=answer(route)), "stop"
    assert step == 5 and follow_up in prompt and answer(route) in prompt and document(route) in prompt
    return dict(content="补充完成-" + route), "stop"


class Server(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        route = "pi" if self.path == "/v1/chat/completions" else self.path[1:]
        assert self.headers["Authorization"] == "Bearer " + keys[route]
        with self.server.lock:
            self.server.counts[route] += 1
            step = self.server.counts[route]
        size = int(self.headers["Content-Length"])
        assert 0 < size < 2_000_000
        body = json.loads(self.rfile.read(size))
        delta, reason = respond(route, step, body, self.server.barrier)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for d, fin in [({"role": "assistant", **delta}, None), ({}, reason)]:
            data = dict(
                id="trial",
                created=1,
                model=body["model"],
                object="chat.completion.chunk",
                choices=[dict(index=0, delta=d, finish_reason=fin)],
            )
            if fin and route != "pi":
                data["usage"] = dict(prompt_tokens=13, completion_tokens=4)
            self.wfile.write(("data: " + json.dumps(data) + "\n\n").encode())
        self.wfile.write(b"data: [DONE]\n\n")


def build(temp, port):
    engine = Path("internal/agent/engine.go").resolve()
    src = engine.read_text()
    for r, url in endpoints.items():
        assert src.count(url) == 1
        src = src.replace(url, f"http://127.0.0.1:{port}/{r}")
    stub = temp / "engine.go"
    stub.write_text(src)
    path = temp / "overlay.json"
    path.write_text(json.dumps(dict(Replace={str(engine): str(stub)})))
    exe = temp / "core-test"
    subprocess.run(["go", "build", "-overlay", str(path), "-o", str(exe), "./cmd/fewpeers"], check=True)
    return exe


def setup(app):
    assert app.call("snapshot")["connections"]["pi"]["available"]
    for r in endpoints:
        app.call("key.set", route=r, key=keys[r], remembered=False)


def target(r):
    t = dict(route=r, model=("fixture/" if r == "pi" else "") + models[r])
    if r in ("deepseek", "glm"):
        t["effort"] = "none"
    return t


def exercise(exe, home, port):
    profile = home / ".pi/agent"
    profile.mkdir(parents=True)
    project = home / "materials"
    project.mkdir()
    fixture = dict(
        api="openai-completions",
        baseUrl=f"http://127.0.0.1:{port}/v1",
        apiKey=keys["pi"],
        models=[dict(id="demo-pi")],
    )
    (profile / "models.json").write_text(json.dumps({"providers": {"fixture": fixture}}))
    (profile / "settings.json").write_text(
        json.dumps(dict(defaultProvider="fixture", defaultModel="demo-pi", retry=dict(enabled=False)))
    )
    people = list(map(target, candidates))
    with start(exe, home, loopback=True) as app:
        setup(app)
        project_id = app.call("project.save", name="筹备组", folder=str(project))["id"]
        app.call("project.select", projectID=project_id)
        chat = app.call(
            "chat.send",
            projectID=project_id,
            prompt=question,
            targets=people,
            files=[dict(name="安排.txt", text=material)],
            review=dict(target=target("gemini"), criteria=criteria),
        )["id"]
        app.complete(4)
        first = app.call("snapshot")["workspace"]["chats"][0]["turns"][0]
        assert first["judge"]["text"] == "采用乙方案" and first["judge"]["inputTokens"] == 26
        assert len(first["replies"]) == len(candidates)
        for r, reply in zip(candidates, first["replies"]):
            assert reply["text"] == answer(r)
            if r != "pi":
                assert reply["documents"] == [dict(name="费用清单.md", text=document(r))]
                assert reply["inputTokens"] == 52 and reply["outputTokens"] == 16
                assert len(reply["actions"]) == 3
    with start(exe, home, loopback=True) as app:
        setup(app)
        app.call("chat.send", projectID=project_id, chatID=chat, prompt=follow_up, targets=people)
        app.complete(3)
        hand = app.call(
            "chat.send",
            projectID=project_id,
            sourceID=chat,
            context=document("deepseek"),
            prompt="只据清单制作志愿者邀请函",
            targets=[target("gemini")],
        )["id"]
        app.complete(4)
        app.call("card.save", projectID=project_id, chatID=hand, title="确认邀请", stage="review")
    with start(exe, home, loopback=True) as app:
        snapshot = app.call("snapshot")
        assert all(not snapshot["connections"][route]["available"] for route in endpoints)
        state = snapshot["workspace"]
        assert len(state["chats"]) == 2 and len(state["chats"][0]["turns"]) == 2
        assert [x["text"] for x in state["chats"][0]["turns"][1]["replies"]] == [
            "补充完成-" + r for r in candidates
        ]
        assert state["cards"][0]["chatID"] == hand and state["chats"][1]["sourceID"] == chat
        assert state["chats"][1]["turns"][0]["replies"][0]["text"] == "已根据所选清单起草邀请函"
    disk = state_text(home)
    assert all(v not in disk for v in [KEY, "local-continuation", "Bearer "])
    assert not list(project.rglob("费用清单.md"))


def check_counts(counts):
    assert counts == dict(deepseek=5, glm=5, gemini=3, pi=2)
    print(
        "PASS mixed loopback",
        dict(counts),
        "3 launches, 2 docs, 3-way barrier, reviewer, independent follow-up, selected handoff and task",
    )


def main():
    if not __debug__:
        raise SystemExit("Run this check without disabling assertions")
    signal.signal(signal.SIGALRM, timeout)
    signal.alarm(80)
    with (
        http.server.ThreadingHTTPServer(("127.0.0.1", 0), Server) as server,
        tempfile.TemporaryDirectory() as tmp,
    ):
        server.counts = collections.Counter()
        server.lock = threading.Lock()
        server.barrier = threading.Barrier(3)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        where = Path(tmp).resolve()
        try:
            exe = build(where, server.server_port)
            exercise(exe, where / "home", server.server_port)
        finally:
            server.shutdown()
            worker.join()
        check_counts(server.counts)


if __name__ == "__main__":
    main()
