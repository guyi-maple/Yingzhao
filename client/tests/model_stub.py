"""Deterministic Chat Completions test double. Only used by integration tests."""
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Event, Thread, Lock
import re


class Model(BaseHTTPRequestHandler):
    calls = []
    gate = Event()
    busy = Event()
    lock = Lock()
    active = 0
    peak = 0

    def do_POST(self):
        assert self.path in ("/chat/completions", "/v1/chat/completions")
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert self.headers["Authorization"] == "Bearer test-only"
        assert body["model"] == "test"
        text = body["messages"][-1]["content"]
        self.calls.append(text)
        file = {"type": "file"}
        tools = [dict(name="count_lines", description="统计文本换行符", inputs={"file": file},
                      args=["--lines", "$file"])]
        if text.startswith("seq "):
            tools = [dict(name="sequence", description="生成数字序列", args=["-s", "$separator", "$last"],
                          inputs={"last": {"type": "integer"}, "separator": {"type": "enum", "choices": ["A", "B"]}})]
        if text.startswith("cat "):
            tools = [dict(name="join_files", description="拼接", args=["$number", "$a", "$b"],
                          inputs={"a": file, "b": file, "number": {"type": "boolean", "flag": "-n"}})]
        if text.startswith("echo "):
            tools = [dict(name="say", description="打印", args=["$message"], inputs={"message": {"type": "string"}})]
        if text.startswith("kubectl "):
            tools = [dict(name=name, description=command, inputs={"config": file},
                          args=["config", command, "--kubeconfig", "$config"])
                     for name, command in [("current_context", "current-context"), ("list_clusters", "get-clusters")]]
        if text.startswith("ffmpeg "):
            video = dict(type="file", mime="video/*")
            tools = [
                dict(name="extract_frame", description="指定秒数截图",
                     inputs=dict(video=video, seconds=dict(type="number", minimum=0)),
                     args=["-ss", "$seconds", "-protocol_whitelist", "file", "-format_whitelist",
                           "mov,matroska,webm", "-i", "$video", "-vframes", "1", "$output"],
                     output=dict(name="frame.png", mime="image/png")),
                dict(name="trim_video", description="裁剪", inputs=dict(video=video, duration=dict(type="number")),
                     args=["-i", "$video", "-t", "$duration", "$output"],
                     output=dict(name="clip.mp4", mime="video/mp4")),
                dict(name="extract_audio", description="提取音频", inputs=dict(video=video),
                     args=["-i", "$video", "-vn", "$output"], output=dict(name="audio.wav", mime="audio/x-wav")),
                dict(name="unsafe", description="越界", inputs={}, args=["/bin/sh"])]
        if "bad-template" in text:
            tools[0]["args"].insert(0, "/bin/sh")
        if text.startswith("wc unavailable") or text.strip().endswith("\nunavailable"):
            self.send_error(503)
            return
        reply = {"description": "测试软件", "tools": [] if "no-tools" in text else tools}
        if "capabilities" in body["messages"][0]["content"]:
            reply = {"description": "测试软件", "capabilities": [
                dict(name="count_lines", description="行数", keywords=["--lines"])]}
            if text.startswith("ffmpeg "):
                reply["capabilities"] = [dict(name=tool["name"], description=tool["description"], keywords=[flag, "last_command"])
                                         for tool, flag in zip(tools, ["-vframes", "-t", "-vn"])]
            if text.startswith("kubectl "):
                reply["capabilities"] = [dict(name=tool["name"], description=tool["description"],
                                              keywords=["config " + tool["args"][1], "--kubeconfig"])
                                         for tool in tools if tool["args"][1] in text]
            if "batch-test" in text:
                reply["capabilities"] = [dict(name=f"task{i}", keywords=["--lines"]) for i in range(13)]
        elif "batch-test" in text:
            with Model.lock:
                Model.active += 1
                Model.peak = max(Model.peak, Model.active)
                if Model.active == 3:
                    Model.busy.set()
            Model.gate.wait(10)
            with Model.lock:
                Model.active -= 1
            if "目标 task4 " in text or "fail-all" in text:
                self.send_error(503)
                return
            reply["tools"] = [dict(tools[0], name=name) for name in re.findall(r"目标 (task\d+) ", text)]
        elif "\n目标 " in text:
            reply["tools"] = [tool for tool in tools if f"目标 {tool['name']} " in text]
        if "new-name" in text:
            tools[0]["name"] = "new_lines"
        content = json.dumps(reply)
        data = json.dumps({"choices": [{"message": {"content": content}}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def start():
    server = ThreadingHTTPServer(("127.0.0.1", 0), Model)
    Thread(target=server.serve_forever, daemon=True).start()
    return server
