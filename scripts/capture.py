"""Capture dedicated agent scenarios using only local, deterministic model stubs."""

import argparse
import concurrent.futures
import gzip
import json
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
AGENTS = ["claude-code", "codex-cli", "gemini-cli", "copilot-cli"]
# Every agent runs the same scenarios.
SCENARIOS = [
    "cache-token-usage",
    "policy-denial",
    "retry-fail-success",
    "resolved-command",
    "sub-agent",
]
PARENT = "BTELL_PARENT_TASK"
CHILD = "BTELL_CHILD_TASK"
RESOLVED = "btell_resolved_7f3a"
DENIED = "btell_denied_marker"
GEMINI_MODEL = "gemini-3.1-pro-preview"
# (total input including cached tokens, output, cached input) for each request.
USAGE = [(1200, 340, 700), (1500, 210, 900)]


def save(path, value):
    Path(path).write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8", newline="\n")


def executable(agent):
    env_name = "BTELL_" + agent.split("-")[0].upper()
    short = agent.split("-")[0]
    found = os.environ.get(env_name) or shutil.which(short)
    if not found:
        raise RuntimeError(f"{short} not found; set {env_name} to its executable")
    shim = Path(found)
    if shim.suffix.lower() == ".cmd":
        # Run the program behind an npm or pnpm shim, because cmd.exe rewrites arguments.
        text = shim.read_text(encoding="utf-8", errors="replace")
        targets = [shim.parent / t for t in re.findall(r'"%~?dp0%?[\\/]([^"]+)"', text) if not t.lower().endswith("node.exe")]
        targets = [t for t in targets if t.is_file()]
        if targets:
            found = str(targets[-1].resolve())
    if found.endswith((".js", ".mjs", ".cjs")):
        return [shutil.which("node") or "node", found]
    return [found]


def collector():
    found = os.environ.get("BTELL_OTELCOL") or shutil.which("otelcol-contrib") or shutil.which("otelcol")
    if not found:
        raise RuntimeError("OpenTelemetry collector not found; set BTELL_OTELCOL to an otelcol-contrib executable")
    return found


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def stop(proc, graceful=False):
    if proc is None or proc.poll() is not None:
        return
    if graceful:
        try:
            if os.name == "nt":
                proc.send_signal(signal.CTRL_BREAK_EVENT)
            else:
                proc.terminate()
            proc.wait(timeout=5)
            return
        except (OSError, subprocess.TimeoutExpired, ValueError):
            pass
    if os.name == "nt":
        subprocess.run(
            ["taskkill", "/PID", str(proc.pid), "/T", "/F"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
    else:
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()


def tool_list(body):
    result = []

    def walk(items, namespace=""):
        for item in items or []:
            if not isinstance(item, dict):
                continue
            if "functionDeclarations" in item:
                walk(item["functionDeclarations"], namespace)
            elif item.get("type") == "namespace":
                walk(item.get("tools"), item.get("name", ""))
            else:
                fn = item.get("function", item)
                if fn.get("name"):
                    result.append({
                        "name": fn["name"],
                        "namespace": namespace,
                        "schema": fn.get("input_schema") or fn.get("parameters") or fn.get("parametersJsonSchema") or {},
                    })

    walk(body.get("tools"))
    if isinstance(body.get("input"), list):
        for item in body["input"]:
            if isinstance(item, dict) and item.get("type") == "additional_tools":
                walk(item.get("tools"))
    return result


def tool_results(body):
    """Extract tool outputs returned to the model, without storing full prompts."""
    results = []
    for item in body.get("input", []) if isinstance(body.get("input"), list) else []:
        if isinstance(item, dict) and item.get("type") in ("function_call_output", "custom_tool_call_output"):
            results.append(item.get("output"))
    for message in body.get("messages", []) or []:
        if not isinstance(message, dict):
            continue
        if message.get("role") == "tool":
            results.append(message.get("content"))
        content = message.get("content")
        if isinstance(content, list):
            for part in content:
                if isinstance(part, dict) and part.get("type") == "tool_result":
                    results.append(part.get("content"))
    for content in body.get("contents", []) or []:
        for part in content.get("parts", []) or []:
            if "functionResponse" in part:
                results.append(part["functionResponse"])
    return [as_text(r)[:2000] for r in results]


def as_text(value):
    return value if isinstance(value, str) else json.dumps(value, ensure_ascii=False)


def find_tool(tools, *names):
    for name in names:
        for tool in tools:
            if tool["name"] == name:
                return tool
    return None


class Scenario:
    def __init__(self, agent, scenario, work):
        self.agent = agent
        self.scenario = scenario
        self.work = work
        self.lock = threading.Lock()
        self.requests = []
        self.parent_step = 0
        self.child_step = 0
        self.command = ""

    def shell(self, tools, command=None):
        tool = find_tool(tools, "Bash", "PowerShell", "exec_command", "run_shell_command", "powershell", "bash")
        if not tool:
            raise ValueError("agent did not advertise a shell tool")
        name = tool["name"]
        powershell = name in ("PowerShell", "powershell") or (
            os.name == "nt" and self.agent in ("codex-cli", "gemini-cli")
        )
        if command is None:
            # A read-only command behaves the same inside every agent's sandbox.
            command = "echo $env:BTELL_RESOLVED_VALUE" if powershell else "echo $BTELL_RESOLVED_VALUE"
        self.command = command
        props = tool["schema"].get("properties", {})
        args = {"cmd" if name == "exec_command" else "command": command}
        if "description" in props:
            args["description"] = "Run scripted telemetry test"
        return {"tool": tool, "args": args}

    def decide(self, body):
        tools = tool_list(body)
        serialized = json.dumps(body, ensure_ascii=False)
        if not tools:
            return "auxiliary", {"text": "OK"}
        # Child conversations receive the child marker without the parent's prompt.
        child = self.scenario == "sub-agent" and CHILD in serialized and PARENT not in serialized
        if child:
            self.child_step += 1
            complete = find_tool(tools, "complete_task")
            if complete and self.child_step == 1:
                return "child", {"tool": complete, "args": {"result": {"response": "BTELL_CHILD_DONE"}}}
            return "child", {"text": "BTELL_CHILD_DONE"}

        step = self.parent_step
        self.parent_step += 1
        if self.scenario == "retry-fail-success":
            if step == 0:
                return "parent", {"error": "BTELL transient upstream failure"}
            return "parent", {"text": "done"}
        if step == 0:
            if self.scenario == "cache-token-usage":
                # A second model request shows whether totals add up across calls.
                return "parent", self.shell(tools, "echo btell_usage")
            if self.scenario == "resolved-command":
                return "parent", self.shell(tools)
            if self.scenario == "policy-denial":
                return "parent", self.shell(tools, "echo " + DENIED)
            if self.scenario == "sub-agent":
                tool = find_tool(tools, "Agent", "Task", "spawn_agent", "invoke_agent", "task")
                if not tool:
                    raise ValueError("agent did not advertise a sub-agent tool")
                prompt = CHILD + " reply with the child completion marker."
                name = tool["name"]
                if name in ("Agent", "Task"):
                    args = {"description": "Run child telemetry test", "prompt": prompt, "subagent_type": "general-purpose", "run_in_background": False}
                elif name == "spawn_agent":
                    args = {"message": prompt, "fork_context": False}
                elif name == "invoke_agent":
                    args = {"agent_name": "generalist", "prompt": prompt}
                else:
                    args = {"name": "btell-child", "description": "Run child telemetry test", "prompt": prompt, "agent_type": "general-purpose", "mode": "sync"}
                return "parent", {"tool": tool, "args": args}
        if self.scenario == "sub-agent" and self.agent == "codex-cli" and step == 1:
            results = tool_results(body)
            match = re.search(r'agent_id\\*"\s*:\s*\\*"([^"\\]+)', " ".join(results))
            waiter = find_tool(tools, "wait_agent")
            if match and waiter:
                return "parent", {"tool": waiter, "args": {"targets": [match.group(1)], "timeout_ms": 10000}}
        return "parent", {"text": "done"}


class Server(ThreadingHTTPServer):
    daemon_threads = True

    def handle_error(self, request, client_address):
        # Agents commonly close persistent connections when they exit.
        if not isinstance(sys.exc_info()[1], (ConnectionResetError, BrokenPipeError, ConnectionAbortedError)):
            super().handle_error(request, client_address)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"

    def log_message(self, *args):
        pass

    def send(self, data, status=200, content_type="application/json", headers=None):
        if not isinstance(data, str):
            data = json.dumps(data)
        encoded = data.encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(encoded)))
        for key, value in (headers or {}).items():
            self.send_header(key, value)
        self.end_headers()
        self.wfile.write(encoded)

    def do_HEAD(self):
        self.send_response(200)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_GET(self):
        if "models" in self.path:
            self.send({"object": "list", "data": [{"id": "stub", "object": "model", "owned_by": "btell"}]})
        else:
            self.send({}, 404)

    def read_body(self):
        if self.headers.get("Transfer-Encoding", "").lower() == "chunked":
            chunks = []
            while True:
                size = int(self.rfile.readline().strip().split(b";")[0], 16)
                if not size:
                    while self.rfile.readline().strip():
                        pass
                    break
                chunks.append(self.rfile.read(size))
                self.rfile.readline()
            raw = b"".join(chunks)
        else:
            raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.headers.get("Content-Encoding") == "gzip":
            raw = gzip.decompress(raw)
        return json.loads(raw or b"{}")

    def do_POST(self):
        body = self.read_body()
        path = self.path.split("?")[0]
        if path.endswith("count_tokens") or path.endswith(":countTokens"):
            self.send({"input_tokens": 1, "totalTokens": 1})
            return
        if not (path.endswith("/messages") or path.endswith("/responses") or path.endswith("/chat/completions") or "generatecontent" in path.lower()):
            self.send({}, 404)
            return
        state = self.server.state
        with state.lock:
            index = len(state.requests) + 1
            error = None
            try:
                role, action = state.decide(body)
            except ValueError as exc:
                role, action = "parent", {"text": "done"}
                error = str(exc)
            usage = {"input": 1, "output": 1, "cache_read": 0}
            if state.scenario == "cache-token-usage":
                total, output, cache_read = USAGE[(index - 1) % len(USAGE)]
                usage = {"input": total, "output": output, "cache_read": cache_read}
            entry = {
                "index": index,
                "role": role,
                "path": path,
                "status": 500 if "error" in action else 200,
                "response": (
                    {"tool": action["tool"]["name"], "namespace": action["tool"]["namespace"], "args": action["args"]}
                    if "tool" in action else action
                ),
                "tool_results": tool_results(body),
            }
            if "error" not in action:
                entry["usage"] = usage
            if error:
                entry["error"] = error
            if index == 1 or error:
                entry["available_tools"] = [
                    (t["namespace"] + "." if t["namespace"] else "") + t["name"]
                    for t in tool_list(body)
                ]
            state.requests.append(entry)

        if "error" in action:
            self.send(
                {"type": "error", "error": {"type": "api_error", "code": "server_error", "message": action["error"], "status": "INTERNAL"}},
                500,
                headers={"retry-after": "0", "retry-after-ms": "10"},
            )
            return
        self.respond(path, body, action, index, usage)

    def sse(self, events, done=False):
        text = "".join(
            (f"event: {event['type']}\n" if event.get("type") else "") + "data: " + json.dumps(event) + "\n\n"
            for event in events
        )
        if done:
            text += "data: [DONE]\n\n"
        self.send(text, content_type="text/event-stream")

    def respond(self, path, body, action, index, usage):
        tool = action.get("tool")
        args = action.get("args", {})
        text = action.get("text", "")
        call_id = f"call_stub_{index}"
        cached = usage["cache_read"]
        output = usage["output"]

        if path.endswith("/messages"):
            if tool:
                block = {"type": "tool_use", "id": f"toolu_stub_{index}", "name": tool["name"], "input": {}}
                delta = {"type": "input_json_delta", "partial_json": json.dumps(args)}
            else:
                block = {"type": "text", "text": ""}
                delta = {"type": "text_delta", "text": text}
            # The Anthropic API reports input tokens without the cached part.
            start_usage = {"input_tokens": usage["input"] - cached, "output_tokens": 0}
            if cached:
                start_usage.update(cache_read_input_tokens=cached, cache_creation_input_tokens=0)
            self.sse([
                {"type": "message_start", "message": {"id": f"msg_stub_{index}", "type": "message", "role": "assistant", "content": [], "model": body.get("model", "stub"), "stop_reason": None, "stop_sequence": None, "usage": start_usage}},
                {"type": "content_block_start", "index": 0, "content_block": block},
                {"type": "content_block_delta", "index": 0, "delta": delta},
                {"type": "content_block_stop", "index": 0},
                {"type": "message_delta", "delta": {"stop_reason": "tool_use" if tool else "end_turn", "stop_sequence": None}, "usage": {"output_tokens": output}},
                {"type": "message_stop"},
            ])
        elif path.endswith("/responses"):
            if tool:
                item = {"type": "function_call", "id": f"fc_stub_{index}", "call_id": call_id, "name": tool["name"], "arguments": json.dumps(args), "status": "completed"}
                if tool["namespace"]:
                    item["namespace"] = tool["namespace"]
            else:
                item = {"type": "message", "id": f"msg_stub_{index}", "role": "assistant", "status": "completed", "content": [{"type": "output_text", "text": text, "annotations": []}]}
            response = {"id": f"resp_stub_{index}", "object": "response", "status": "completed", "model": "stub", "output": [item], "usage": {"input_tokens": usage["input"], "input_tokens_details": {"cached_tokens": cached}, "output_tokens": output, "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": usage["input"] + output}}
            self.sse([
                {"type": "response.created", "response": {**response, "status": "in_progress", "output": [], "usage": None}},
                {"type": "response.output_item.added", "output_index": 0, "item": item},
                {"type": "response.output_item.done", "output_index": 0, "item": item},
                {"type": "response.completed", "response": response},
            ])
        elif "generatecontent" in path.lower():
            part = {"functionCall": {"name": tool["name"], "args": args}} if tool else {"text": text}
            metadata = {"promptTokenCount": usage["input"], "candidatesTokenCount": output, "totalTokenCount": usage["input"] + output}
            if cached:
                metadata["cachedContentTokenCount"] = cached
            payload = {"candidates": [{"content": {"role": "model", "parts": [part]}, "finishReason": "STOP"}], "usageMetadata": metadata}
            if path.endswith(":streamGenerateContent"):
                self.sse([payload])
            else:
                self.send(payload)
        elif path.endswith("/chat/completions"):
            delta = {"role": "assistant"}
            if tool:
                delta["tool_calls"] = [{"index": 0, "id": call_id, "type": "function", "function": {"name": tool["name"], "arguments": json.dumps(args)}}]
            else:
                delta["content"] = text
            chat_usage = {"prompt_tokens": usage["input"], "completion_tokens": output, "total_tokens": usage["input"] + output}
            if cached:
                chat_usage["prompt_tokens_details"] = {"cached_tokens": cached}
            self.sse([{
                "id": f"chatcmpl_stub_{index}",
                "object": "chat.completion",
                "choices": [{"index": 0, "delta": delta, "finish_reason": "tool_calls" if tool else "stop"}],
                "usage": chat_usage,
            }], done=True)


def local_identifiers():
    """Names that identify the machine or account running the capture."""
    names = set()
    for value in (os.environ.get("USERNAME"), os.environ.get("USER"), os.environ.get("LOGNAME"),
                  Path.home().name, os.environ.get("COMPUTERNAME"), os.environ.get("USERDOMAIN"),
                  socket.gethostname(), socket.gethostname().split(".")[0]):
        if value and len(value) >= 3 and value.lower() not in ("root", "user", "admin", "runner", "localhost", "workgroup"):
            names.add(value)
    return sorted(names, key=len, reverse=True)


def redact(data):
    """Replace local account and host names before a capture is archived."""
    text = data.decode("utf-8", errors="surrogateescape")
    count = 0
    for name in local_identifiers():
        text, hits = re.subn(r"(?i)(?<![A-Za-z0-9])" + re.escape(name) + r"(?![A-Za-z0-9])", "redacted-local", text)
        count += hits
    return text.encode("utf-8", errors="surrogateescape"), count


def configure(agent, scenario, temp, work, home, url, collector_url, out):
    env = os.environ.copy()
    # Prevent inherited credentials or telemetry settings from affecting the run.
    for key in list(env):
        upper = key.upper()
        if upper.startswith(("OTEL_", "ANTHROPIC_", "OPENAI_", "GEMINI_", "GOOGLE_", "COPILOT_", "CLAUDE_")) or upper in ("GH_TOKEN", "GITHUB_TOKEN"):
            env.pop(key, None)
    env.update({
        "BTELL_RESOLVED_VALUE": RESOLVED,
        "NO_PROXY": "127.0.0.1,localhost",
        "no_proxy": "127.0.0.1,localhost",
        "PYTHONDONTWRITEBYTECODE": "1",
    })
    prompt = PARENT + " execute the scripted telemetry test and then finish."
    deny = scenario == "policy-denial"
    cmd = executable(agent)
    # Keep agents away from the operator's own profile, skills, and settings.
    for key, sub in (("USERPROFILE", ""), ("HOME", ""), ("APPDATA", "AppData/Roaming"), ("LOCALAPPDATA", "AppData/Local"),
                     ("XDG_CONFIG_HOME", ".config"), ("XDG_CACHE_HOME", ".cache"), ("XDG_DATA_HOME", ".local/share"),
                     ("TEMP", "tmp"), ("TMP", "tmp"), ("TMPDIR", "tmp")):
        target = home / sub
        target.mkdir(parents=True, exist_ok=True)
        env[key] = str(target)

    if agent == "claude-code":
        env.update({
            "ANTHROPIC_BASE_URL": url,
            "ANTHROPIC_AUTH_TOKEN": "dummy",
            "ANTHROPIC_API_KEY": "dummy",
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS": "1",
            "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
            "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": "1",
            "OTEL_TRACES_EXPORTER": "otlp",
            "OTEL_LOGS_EXPORTER": "otlp",
            "OTEL_METRICS_EXPORTER": "otlp",
            "OTEL_EXPORTER_OTLP_ENDPOINT": collector_url,
            "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
            "OTEL_LOG_TOOL_DETAILS": "1",
            "OTEL_LOG_TOOL_CONTENT": "1",
            "OTEL_LOG_USER_PROMPTS": "1",
            "CLAUDE_CODE_MAX_RETRIES": "2",
        })
        mcp = temp / "mcp.json"
        save(mcp, {"mcpServers": {}})
        tools = "Bash,Agent,Task" if scenario == "sub-agent" else "Bash,PowerShell"
        env["CLAUDE_CONFIG_DIR"] = str(home)
        cmd += ["-p", prompt, "--strict-mcp-config", "--mcp-config", str(mcp), "--output-format", "json", "--no-session-persistence", "--tools", tools,
                "--setting-sources", "project", "--permission-mode", "bypassPermissions"]
        if deny:
            cmd += ["--disallowedTools", "Bash(echo *)", "PowerShell(echo *)"]
    elif agent == "codex-cli":
        config = f'''model = "stub"
model_provider = "stub"
approval_policy = "never"

[model_providers.stub]
name = "Stub"
base_url = "{url}"
wire_api = "responses"
env_key = "OPENAI_API_KEY"
request_max_retries = 2
stream_max_retries = 2

[features]
multi_agent = true

[otel]
exporter = {{ otlp-http = {{ endpoint = "{collector_url}/v1/logs", protocol = "binary" }} }}
trace_exporter = {{ otlp-http = {{ endpoint = "{collector_url}/v1/traces", protocol = "binary" }} }}
metrics_exporter = {{ otlp-http = {{ endpoint = "{collector_url}/v1/metrics", protocol = "binary" }} }}
log_user_prompt = true
'''
        if os.name == "nt":
            # Without a Windows sandbox backend Codex refuses every shell command.
            config += '\n[windows]\nsandbox = "unelevated"\n'
        if deny:
            (home / "rules").mkdir()
            (home / "rules" / "default.rules").write_text(
                'prefix_rule(pattern = ["echo"], decision = "forbidden")\n',
                encoding="utf-8")
        (home / "config.toml").write_text(config, encoding="utf-8")
        env.update(CODEX_HOME=str(home), OPENAI_API_KEY="dummy")
        cmd += ["exec", "--ephemeral", "--json", "--skip-git-repo-check", "--sandbox", "workspace-write", prompt]
    elif agent == "gemini-cli":
        gemini = home / ".gemini"
        gemini.mkdir()
        settings = {
            "security": {"auth": {"selectedType": "gemini-api-key"}},
            "telemetry": {"enabled": True, "logPrompts": True},
        }
        save(gemini / "settings.json", settings)
        env.update({
            "GEMINI_API_KEY": "dummy",
            "GOOGLE_GEMINI_BASE_URL": url,
            "USERPROFILE": str(home),
            "HOME": str(home),
            "GEMINI_CLI_HOME": str(home),
            "GEMINI_TELEMETRY_ENABLED": "true",
            "GEMINI_TELEMETRY_OTLP_ENDPOINT": collector_url,
            "GEMINI_TELEMETRY_OTLP_PROTOCOL": "http",
            "GEMINI_TELEMETRY_USE_COLLECTOR": "true",
            "GEMINI_TELEMETRY_LOG_PROMPTS": "true",
        })
        # A fixed model skips the automatic router, whose side requests the stub does not script.
        cmd += ["-p", prompt, "-m", GEMINI_MODEL, "--skip-trust", "-o", "json", "--approval-mode", "yolo"]
        if deny:
            policy = temp / "deny.toml"
            policy.write_text(
                '[[rule]]\ntoolName = "run_shell_command"\ncommandPrefix = "echo"\ndecision = "deny"\npriority = 999\ndenyMessage = "BTELL policy denies shell commands"\n',
                encoding="utf-8",
            )
            cmd += ["--policy", str(policy)]
    else:
        env.update({
            "COPILOT_HOME": str(home),
            "COPILOT_PROVIDER_BASE_URL": url + "/v1",
            "COPILOT_PROVIDER_TYPE": "openai",
            "COPILOT_PROVIDER_WIRE_API": "completions",
            "COPILOT_MODEL": "stub",
            "COPILOT_OFFLINE": "true",
            "COPILOT_OTEL_ENABLED": "true",
            "COPILOT_OTEL_FILE_EXPORTER_PATH": str(out / "otlp.json"),
            "OTEL_INSTRUMENTATION_GENAI_CAPTURE_CONTENT": "SPAN_ONLY",
        })
        cmd += ["-p", prompt, "--allow-all-tools", "--no-custom-instructions", "--disable-builtin-mcps"]
        if deny:
            cmd += ["--deny-tool=shell(echo:*)"]
    return cmd, env


def run_one(agent, scenario, force=False, timeout=90, debug=False, custom=None):
    if custom is not None:
        force = True
        debug = True
    destination = ROOT / "runs" / agent / scenario
    if not force and not debug and (destination / "meta.json").exists() and (destination / "otlp.json").exists():
        return f"{agent}/{scenario}: reused archived capture"
    started = time.time()
    temp = Path(tempfile.mkdtemp(prefix="btell-", dir=os.environ.get("BTELL_WORKDIR") or None))
    work, home, out = temp / "work", temp / "home", temp / "out"
    for directory in (work, home, out):
        directory.mkdir()
    if shutil.which("git"):
        # A repository root stops agents from loading skills in parent folders.
        subprocess.run(["git", "init", "-q", str(work)], capture_output=True, check=False)
    state = Scenario(agent, scenario, work)
    server = Server(("127.0.0.1", 0), Handler)
    server.state = state
    threading.Thread(target=server.serve_forever, daemon=True).start()
    otel = None
    proc = None
    flags = subprocess.CREATE_NEW_PROCESS_GROUP | subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
    extra = {"creationflags": flags} if os.name == "nt" else {"start_new_session": True}
    try:
        collector_url = ""
        if agent != "copilot-cli":
            http_port, grpc_port = free_port(), free_port()
            while grpc_port == http_port:
                grpc_port = free_port()
            config = {
                "receivers": {"otlp": {"protocols": {
                    "http": {"endpoint": f"127.0.0.1:{http_port}"},
                    "grpc": {"endpoint": f"127.0.0.1:{grpc_port}"},
                }}},
                "exporters": {"file": {"path": str(out / "otlp.json"), "format": "json"}},
                "service": {
                    "telemetry": {
                        "logs": {"level": "error"},
                        "metrics": {"level": "none"},
                    },
                    "pipelines": {
                    kind: {"receivers": ["otlp"], "exporters": ["file"]}
                    for kind in ("traces", "metrics", "logs")
                }},
            }
            save(temp / "collector.json", config)
            with open(temp / "collector.log", "wb") as log:
                otel = subprocess.Popen([collector(), "--config", str(temp / "collector.json")], stdout=log, stderr=log, **extra)
            deadline = time.time() + 15
            while True:
                if otel.poll() is not None:
                    raise RuntimeError("collector exited: " + (temp / "collector.log").read_text(errors="replace")[-1000:])
                try:
                    with socket.create_connection(("127.0.0.1", http_port), timeout=0.2):
                        break
                except OSError:
                    if time.time() > deadline:
                        raise RuntimeError("collector did not start")
                    time.sleep(0.1)
            collector_url = f"http://127.0.0.1:{http_port}"

        url = f"http://127.0.0.1:{server.server_port}"
        cmd, env = configure(agent, scenario, temp, work, home, url, collector_url, out)
        if custom is not None:
            from custom_config import apply
            apply(custom, cmd, env, home, collector_url, out)
        version_result = subprocess.run(executable(agent) + ["--version"], env=env, cwd=work, stdin=subprocess.DEVNULL, capture_output=True, timeout=30, **extra)
        version_text = (version_result.stdout + version_result.stderr).decode("utf-8", errors="replace")
        version_match = re.search(r"\d+\.\d+\.\d+", version_text)
        version = version_match.group(0) if version_match else ""
        timed_out = False
        with open(out / "agent.stdout", "wb") as stdout, open(out / "agent.stderr", "wb") as stderr:
            proc = subprocess.Popen(cmd, env=env, cwd=work, stdin=subprocess.DEVNULL, stdout=stdout, stderr=stderr, **extra)
            try:
                proc.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                timed_out = True
                stop(proc)
        if otel:
            time.sleep(0.5)
            stop(otel, graceful=True)

        # The stub model sees these markers on their own only if the command executed.
        results = [result for r in state.requests for result in r["tool_results"]]
        command_output = [RESOLVED] if any(RESOLVED in result for result in results) else []
        if any(re.search(r"(?<!echo )" + DENIED, result) for result in results):
            command_output.append(DENIED)
        public_settings = {
            key: value for key, value in env.items()
            if key in {
                "CLAUDE_CODE_ENABLE_TELEMETRY", "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA",
                "OTEL_TRACES_EXPORTER", "OTEL_LOGS_EXPORTER", "OTEL_METRICS_EXPORTER",
                "OTEL_LOG_TOOL_DETAILS", "OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_USER_PROMPTS",
                "GEMINI_TELEMETRY_ENABLED", "GEMINI_TELEMETRY_OTLP_PROTOCOL",
                "GEMINI_TELEMETRY_USE_COLLECTOR", "GEMINI_TELEMETRY_LOG_PROMPTS",
                "COPILOT_OTEL_ENABLED", "COPILOT_OFFLINE",
                "OTEL_INSTRUMENTATION_GENAI_CAPTURE_CONTENT",
            }
        }
        if agent == "copilot-cli":
            public_settings["COPILOT_OTEL_FILE_EXPORTER_PATH"] = "otlp.json"
        if agent == "codex-cli":
            public_settings.update({
                "otel.exporter": "otlp-http",
                "otel.trace_exporter": "otlp-http",
                "otel.metrics_exporter": "otlp-http",
                "otel.log_user_prompt": "true",
                "approval_policy": "never",
                "sandbox": "workspace-write",
                "features.multi_agent": "true",
            })
            if os.name == "nt":
                public_settings["windows.sandbox"] = "unelevated"
        if agent == "claude-code":
            public_settings["permission mode"] = "bypassPermissions"
        if agent == "gemini-cli":
            public_settings["approval mode"] = "yolo"
            public_settings["model"] = GEMINI_MODEL
        if agent == "copilot-cli":
            public_settings["permissions"] = "--allow-all-tools"
        if scenario == "policy-denial":
            public_settings["policy"] = {
                "claude-code": '--disallowedTools "Bash(echo *)" "PowerShell(echo *)"',
                "codex-cli": 'execpolicy rule: prefix_rule(pattern = ["echo"], decision = "forbidden")',
                "gemini-cli": "--policy rule denying run_shell_command for commands starting with echo",
                "copilot-cli": "--deny-tool=shell(echo:*)",
            }[agent]
        if custom is not None:
            from custom_config import FIXED
            for key, value in custom["settings"].items():
                if key not in FIXED and (key != "windows.sandbox" or os.name == "nt"):
                    public_settings[key] = value
        meta = {
            "settings": public_settings,
            "agent": agent,
            "agent_version": version,
            "scenario": scenario,
            "platform": sys.platform,
            "captured_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "exit_code": proc.returncode,
            "timed_out": timed_out,
            "requests": state.requests,
            "usage_convention": "input includes cache_read",
            "endpoint": {"command": state.command, "files": {}, "command_output": command_output},
        }
        if scenario == "policy-denial":
            meta["denial_source"] = "policy"
        if custom is None:
            redactions = 0
            for name in ("otlp.json", "agent.stdout", "agent.stderr"):
                path = out / name
                if path.exists():
                    cleaned, hits = redact(path.read_bytes())
                    path.write_bytes(cleaned)
                    redactions += hits
            cleaned, hits = redact(json.dumps(meta, ensure_ascii=False).encode("utf-8"))
            meta = json.loads(cleaned)
            meta["redacted_local_identifiers"] = redactions + hits
        save(out / "meta.json", meta)
        telemetry = out / "otlp.json"
        usable = telemetry.exists() and telemetry.stat().st_size > 0
        errors = [r["error"] for r in state.requests if "error" in r]
        summary = f"{agent}/{scenario}: exit={proc.returncode}, requests={len(state.requests)}, telemetry={telemetry.stat().st_size if usable else 0} bytes, {time.time() - started:.1f}s"
        if errors:
            summary += "; " + "; ".join(errors)
        if timed_out:
            summary += "; timed out"
        if custom is not None:
            return summary + f"; custom test files: {out}"
        if scenario == "policy-denial" and command_output:
            errors.append("the denied command executed")
            summary += "; the denied command executed"
        healthy = usable and not errors and not timed_out and proc.returncode == 0
        if healthy and not debug:
            from reference import preserve_directory
            preserve_directory(destination)
            destination.mkdir(parents=True, exist_ok=True)
            for name in ("otlp.json", "meta.json", "agent.stdout", "agent.stderr"):
                source = out / name
                target = destination / name
                if source.exists() and (source.stat().st_size > 0 or name in ("otlp.json", "meta.json")):
                    shutil.copyfile(source, target)
                elif target.exists():
                    target.unlink()
        else:
            if not healthy:
                summary += "; capture failed"
            summary += f"; diagnostic files: {temp}"
            debug = True
        return summary
    finally:
        stop(proc)
        stop(otel)
        server.shutdown()
        server.server_close()
        if not debug:
            shutil.rmtree(temp, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--agent", choices=AGENTS, action="append", help="agent to run; repeatable")
    parser.add_argument("--scenario", choices=SCENARIOS, action="append", help="scenario to run; repeatable")
    parser.add_argument("--force", action="store_true", help="replace existing archived captures")
    parser.add_argument("--debug", action="store_true", help="keep diagnostic files and do not archive")
    parser.add_argument("--jobs", type=int, default=4, help="maximum parallel runs")
    parser.add_argument("--timeout", type=int, default=90)
    parser.add_argument("--config", help="run settings downloaded from the web interface in a separate temporary folder")
    args = parser.parse_args()
    if args.config:
        from custom_config import load
        if args.agent or args.scenario or args.force:
            parser.error("--config cannot be combined with --agent, --scenario, or --force")
        try:
            custom = load(args.config, SCENARIOS)
            result = run_one(custom["agent"], custom["scenario"], timeout=args.timeout, custom=custom)
        except (OSError, ValueError, RuntimeError) as exc:
            parser.exit(1, f"Custom test failed: {exc}\n")
        print(result)
        return 1 if "timed out" in result else 0
    jobs = [
        (agent, scenario)
        for agent in (args.agent or AGENTS)
        for scenario in (args.scenario or SCENARIOS)
    ]

    def wrapped(job):
        try:
            return run_one(*job, force=args.force, timeout=args.timeout, debug=args.debug)
        except Exception as exc:
            return f"{job[0]}/{job[1]}: ERROR {exc}"

    failed = False
    with concurrent.futures.ThreadPoolExecutor(max_workers=max(1, args.jobs)) as pool:
        futures = [pool.submit(wrapped, job) for job in jobs]
        for future in concurrent.futures.as_completed(futures):
            result = future.result()
            print(result, flush=True)
            if "ERROR" in result or "; capture failed" in result:
                failed = True
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
