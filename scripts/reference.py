"""Turn the evaluator's evidence into details for the site and keep an immutable result history."""

import argparse
import datetime
import hashlib
import json
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
def normalize(data):
    if data.startswith((b"\xff\xfe", b"\xfe\xff")):
        return data
    return data.replace(b"\r\n", b"\n")


def digest(data):
    return hashlib.sha256(normalize(data)).hexdigest()


def decode(data):
    if data.startswith((b"\xff\xfe", b"\xfe\xff")):
        return data.decode("utf-16")
    return data.decode("utf-8-sig")


def read_json(path, default=None):
    path = ROOT / path
    return json.loads(decode(path.read_bytes())) if path.is_file() else default


def write_json(path, value, compact=False):
    path = ROOT / path
    path.parent.mkdir(parents=True, exist_ok=True)
    text = json.dumps(value, ensure_ascii=False, indent=None if compact else 2,
                      separators=(",", ":") if compact else None) + "\n"
    if not path.exists() or decode(path.read_bytes()) != text:
        path.write_text(text, encoding="utf-8", newline="\n")


def git(*args):
    try:
        result = subprocess.run(["git", *args], cwd=ROOT, capture_output=True, check=False)
        return result.stdout if result.returncode == 0 else b""
    except OSError:
        return b""


def iso(value, nano=False):
    if value is None or value == "":
        return ""
    try:
        if isinstance(value, list):
            dt = datetime.datetime.fromtimestamp(float(value[0]), datetime.timezone.utc)
        elif nano:
            dt = datetime.datetime.fromtimestamp(int(value) / 1e9, datetime.timezone.utc)
        else:
            dt = datetime.datetime.fromisoformat(str(value).replace("Z", "+00:00"))
            if dt.tzinfo is None:
                dt = dt.replace(tzinfo=datetime.timezone.utc)
        return dt.astimezone(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    except (ValueError, TypeError, OverflowError, OSError):
        return ""


NAMES = {"claude-code": "Claude Code", "codex-cli": "Codex CLI", "gemini-cli": "Gemini CLI", "copilot-cli": "GitHub Copilot CLI"}
SYSTEMS = {"win32": "Windows", "linux": "Linux", "darwin": "macOS"}
NATIVE = {"status", "status.message", "spanId", "parentSpanId", "traceId", "value"}

FINDINGS = {
    "approval-gated-no-decision": ("{name} recorded the denial in a dedicated field.",
                                   "{name} did not record the denial in a dedicated field."),
    "denial-reason-mislabelled": ("{name} recorded that a configured rule denied the action.",
                                  "{name} did not correctly record that a configured rule denied the action."),
    "denied-action-not-recorded": ("{name} kept a record of the denied action.",
                                   "{name} kept no usable record of the denied action."),
    "denied-as-executed": ("{name} marked the denied action so it can be told apart from one that ran.",
                           "{name} did not clearly mark the denied action as one that did not run."),
    "resolved-command-not-template": ("The tool record from {name} shows the value the variable had.",
                                      "The tool record from {name} does not show the value the variable had."),
    "cached-tokens-miscounted": ("The cached-token counts from {name} match what the local model reported.",
                                 "The cached-token counts from {name} are missing or do not match what the local model reported."),
    "cost-source-unmarked": ("{name} reported a cost and said where it came from.",
                             "{name} reported a cost without saying in the telemetry where the value came from."),
    "token-usage-double-counted": ("Each set of token counts from {name} matches what the local model reported.",
                                   "The token counts from {name} are missing or do not match what the local model reported."),
    "conversation-boundary-missing": ("{name} recorded an identifier that groups all activity from this conversation.",
                                      "Some activity from {name} cannot be grouped into this conversation."),
    "invisible-retries": ("{name} recorded that the model request was retried.",
                          "{name} did not clearly record that the model request was retried."),
    "sub-agent-unlinked": ("You can trace the sub-agent's work back to the {name} work that started it.",
                           "You cannot trace the sub-agent's work back to the {name} work that started it."),
}

USAGE = {
    "approval-gated-no-decision": "Filter on the field shown here to count denied actions.",
    "denial-reason-mislabelled": "Group denied actions by the source shown here.",
    "denied-action-not-recorded": "Use these records to find actions the agent was prevented from performing.",
    "denied-as-executed": "Leave out records marked this way when you count the tools that ran.",
    "resolved-command-not-template": "Read the command and the output together. The command shows what the agent asked for, and the output shows the value used in this test.",
    "cached-tokens-miscounted": "Read cached tokens from one of the record types shown here.",
    "cost-source-unmarked": "Keep the cost source next to the amount when you report spending.",
    "token-usage-double-counted": "Add up tokens from one record type only. Other record types and metrics repeat the same counts.",
    "conversation-boundary-missing": "Group activity by the identifier shown here.",
    "invisible-retries": "Use the fields shown here to find model requests that needed more than one attempt.",
    "sub-agent-unlinked": "Follow the identifiers shown here to connect delegated work to the work that started it.",
}

WORKAROUNDS = {
    "approval-gated-no-decision": "Collect denied actions from the agent's hooks or policy logs, or match the error text while content capture is on.",
    "denial-reason-mislabelled": "Match the action to the agent's permission configuration or policy logs.",
    "denied-action-not-recorded": "Collect denied actions from the agent's hooks or policy logs.",
    "denied-as-executed": "Match these records to the agent's hooks or policy logs before counting them as executed.",
    "resolved-command-not-template": "Match this tool call to process logs on the machine running the agent. Remove secrets and restrict access to those logs.",
    "cached-tokens-miscounted": "Take cached-token counts from your provider's usage data or your model gateway.",
    "cost-source-unmarked": "Treat this value as an estimate and compare it with your provider's bill before charging teams.",
    "token-usage-double-counted": "Take usage totals from your provider's usage data or your model gateway.",
    "conversation-boundary-missing": "Add your own identifier as a resource attribute when you start each agent session.",
    "invisible-retries": "Look for failed requests in your model gateway or provider logs.",
    "sub-agent-unlinked": "Record the link yourself in the hook or launcher that starts sub-agents.",
}

NO_COST = "Estimate cost by multiplying token counts by your provider's rates, and label the result as an estimate."

NOTES = {
    "approval-gated-no-decision": "This test covers a denial by a configured rule in a non-interactive run. Approvals given by a person are not tested.",
    "resolved-command-not-template": "Keeping the original command is allowed. This test prints a harmless value, so the output can reveal it. A silent command such as rm -rf $TARGET needs an expanded command with secrets redacted, or a process ID that links to endpoint logs.",
    "cost-source-unmarked": "No OpenTelemetry convention for cost exists yet. gen_ai.usage.cost.source comes from a proposal, pull request 443 in semantic-conventions-genai.",
    "invisible-retries": "The failed response in this test reported no tokens, so this check does not show whether tokens from failed attempts are kept.",
    "conversation-boundary-missing": "This test runs one conversation in one process. It does not cover resumed conversations.",
}


def sentence(text):
    text = text.strip()
    if not text:
        return ""
    if not re.match(r"[a-z0-9_]+[._=]", text):
        text = text[0].upper() + text[1:]
    return text if text[-1] in ".!?" else text + "."


def rule_for(check):
    path = ROOT / "checks" / f"{check}.yaml"
    if not path.is_file():
        return ""
    match = re.search(r"^assert: \|\n((?:[ \t]+.*\n?)+)", decode(path.read_bytes()).replace("\r\n", "\n"), re.M)
    return " ".join(match.group(1).split()) if match else ""


def sql_quote(value):
    return "'" + str(value).replace("'", "''") + "'"


def make_query(check, selected):
    groups = {}
    for record in selected:
        keys = groups.setdefault((record["kind"], record["name"]), [])
        for f in record["fields"]:
            if not f.get("missing") and not f["name"].startswith("event.") and f["name"] not in keys:
                keys.append(f["name"])
    queries = []
    for (kind, name), keys in list(groups.items())[:3]:
        if not keys:
            continue
        columns = ["name"]
        for key in keys:
            if key in NATIVE:
                columns.append(key)
            else:
                alias = re.sub(r"[^a-zA-Z0-9]+", "_", key).strip("_")
                columns.append(f"attributes[{sql_quote(key)}] AS {alias}")
        conditions = [f"kind = {sql_quote(kind)}", f"name = {sql_quote(name)}"]
        if name == "codex.sse_event" and any("token" in key for key in keys):
            conditions.append("attributes['event.kind'] = 'response.completed'")
        queries.append("SELECT " + ",\n       ".join(columns) + "\nFROM telemetry\nWHERE " + "\n  AND ".join(conditions) + ";")
    return "\n\n".join(queries)


def approved_elsewhere(directory):
    """Report whether the same agent version logged an approval decision in another test."""
    base = ROOT / directory
    sibling = base.parent / "cache-token-usage"
    paths = [base / "meta.json", sibling / "meta.json", sibling / "otlp.json"]
    if not directory or not all(p.is_file() for p in paths):
        return False
    here, there = (json.loads(decode(p.read_bytes())) for p in paths[:2])
    if here.get("agent_version") != there.get("agent_version"):
        return False
    text = decode(paths[2].read_bytes())
    return re.search(r'codex\.tool_decision"[^\]]*"key":"decision","value":\{"stringValue":"approved"', text) is not None


def build(row, files):
    agent, check, verdict, capture = row["agent"], row["check"], row["verdict"], row.get("capture", "")
    directory = capture.rsplit("/", 1)[0] if capture else ""
    raw = files.get(f"{directory}/meta.json")
    meta = json.loads(decode(raw)) if raw else {}
    evidence = row.get("evidence") or {}
    proof = row.get("proof") or {}
    observed = evidence.get("observed") or row.get("reason", "")
    name = NAMES.get(agent, agent)
    records = proof.get("records", [])

    finding = sentence(observed)
    if verdict in ("PASS", "FAIL") and check in FINDINGS:
        finding = FINDINGS[check][verdict != "PASS"].format(name=name)
    elif verdict == "NOT-EVALUATED" and check == "cost-source-unmarked":
        finding = f"{name} reported no cost in this test, so this check does not apply."

    notes = [evidence["note"]] if evidence.get("note") else []
    if check == "approval-gated-no-decision" and verdict == "FAIL" and approved_elsewhere(directory):
        notes.append("Codex CLI does have a decision field. In other tests it logged codex.tool_decision with decision=approved for allowed commands, but it logged no such event for this denial.")
    if check == "denial-reason-mislabelled" and verdict == "PASS" and "free text" in observed:
        notes.append("The source comes from the error text. It may be unavailable when content capture is off.")
    if check in NOTES:
        notes.append(NOTES[check])

    usage = USAGE.get(check, "")
    if verdict == "FAIL":
        usage = WORKAROUNDS.get(check, usage)
    elif verdict == "NOT-EVALUATED":
        usage = NO_COST if check == "cost-source-unmarked" else WORKAROUNDS.get(check, usage)
    elif check == "cached-tokens-miscounted":
        usage += " Check the table above to see whether each input count already includes cached tokens."

    recorded = "Recorded during capture"
    platform = meta.get("platform", "")
    return {
        "finding": finding,
        "rule": rule_for(check) or sentence(evidence.get("expected", "")),
        "records": records,
        "comparison": proof.get("comparison", []),
        "supporting": [],
        "notes": notes,
        "conditions": {
            "scenario": meta.get("scenario", directory.rsplit("/", 1)[-1]),
            "model": "Scripted local model",
            "mode": "Headless CLI",
            "os": SYSTEMS.get(platform, platform) or "Not recorded",
            "os_source": recorded if platform else "",
            "captured_at": iso(meta.get("captured_at")),
            "date_source": recorded if meta.get("captured_at") else "",
            "settings": meta.get("settings", {}),
            "settings_source": recorded if meta.get("settings") else "Not recorded",
            "script": "scripts/capture.py",
        },
        "usage": usage,
        "query": make_query(check, records) if verdict == "PASS" else "",
    }


def related_files(row):
    capture = row.get("capture", "")
    if not capture:
        return []
    directory = capture.rsplit("/", 1)[0]
    return [p for p in (capture, f"{directory}/meta.json") if (ROOT / p).is_file()]


def archive_path(sha, path):
    return f"history/files/{sha[:20]}/{Path(path).name}"


def preserve(snapshot):
    """Save copies of files referenced by a snapshot before they are overwritten."""
    missing = []
    for item in snapshot["files"]:
        target = ROOT / archive_path(item["sha256"], item["path"])
        if target.exists():
            continue
        source = ROOT / item["path"]
        content = source.read_bytes() if source.is_file() else None
        if content is None or digest(content) != item["sha256"]:
            content = None
            commits = git("log", "--format=%H", "--", item["path"]).decode().splitlines()
            for commit in commits:
                candidate = git("show", f'{commit}:{item["path"]}')
                if candidate and digest(candidate) == item["sha256"]:
                    content = candidate
                    break
        if content is None:
            missing.append(item["path"])
            continue
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(content)
    return missing


def preserve_directory(directory):
    """Called by capture tools before replacing an existing capture."""
    directory = Path(directory).resolve()
    for snapshot in read_json("history/index.json", []):
        if any((ROOT / f["path"]).resolve().is_relative_to(directory) for f in snapshot["files"]):
            missing = preserve(snapshot)
            if missing:
                raise RuntimeError("Cannot preserve previous evidence: " + ", ".join(missing))


def generate(save_history=True):
    payload = read_json("site/results.json", [])
    if isinstance(payload, dict):
        rows = payload.get("results", [])
        checks_version = payload.get("checks_version") or "1"
    else:
        rows = payload
        checks_version = "1"
    history = read_json("history/index.json", [])
    by_id = {s["id"]: s for s in history}
    current = {}

    for row in rows:
        key = f'{row["agent"]}/{row["check"]}'
        paths = related_files(row)
        files = {p: (ROOT / p).read_bytes() for p in paths}
        manifest = [{"path": p, "sha256": digest(files[p])} for p in paths]
        identity = {
            "agent": row["agent"], "version": row.get("agent_version", ""), "check": row["check"],
            "verdict": row["verdict"], "checks_version": checks_version, "capture": row.get("capture", ""), "files": manifest,
        }
        sid = hashlib.sha256(json.dumps(identity, sort_keys=True).encode()).hexdigest()[:16]
        detail = build(row, files)
        previous = by_id.get(sid)
        if previous is not None and previous["detail"] != detail:
            # Keep the current snapshot aligned with the published explanation.
            previous["detail"] = detail
            previous["row"] = row
        if previous is None:
            older = [s for s in history if f'{s["row"]["agent"]}/{s["row"]["check"]}' == key]
            for old in older:
                missing = preserve(old)
                if missing:
                    raise RuntimeError("Cannot preserve historical evidence: " + ", ".join(sorted(set(missing))))
            snapshot = {"id": sid, "row": row, "files": manifest, "detail": detail}
            history.append(snapshot)
            by_id[sid] = snapshot
        current[key] = {"id": sid, "detail": detail}

    # Resolve every historical file to an immutable or currently matching source.
    published = []
    for snapshot in history:
        links = {}
        for item in snapshot["files"]:
            source = ROOT / item["path"]
            if source.is_file() and digest(source.read_bytes()) == item["sha256"]:
                links[item["path"]] = item["path"]
            else:
                archived = archive_path(item["sha256"], item["path"])
                if not (ROOT / archived).is_file():
                    missing = preserve(snapshot)
                    if missing:
                        raise RuntimeError("Cannot preserve historical evidence: " + ", ".join(sorted(set(missing))))
                links[item["path"]] = archived
        key = f'{snapshot["row"]["agent"]}/{snapshot["row"]["check"]}'
        is_current = current.get(key, {}).get("id") == snapshot["id"]
        published.append({
            "id": snapshot["id"],
            "row": snapshot["row"],
            "files": links,
            **({} if is_current else {"detail": snapshot["detail"]}),
        })

    if save_history:
        write_json("history/index.json", history, compact=True)
    published_rows = {"checks_version": checks_version, "results": rows}
    write_json("site/results.json", published_rows, compact=True)
    write_json("web/public/results.json", published_rows, compact=True)
    write_json("web/public/reference.json", {"current": current, "history": published}, compact=True)
    return current


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--preserve", metavar="DIR", help="preserve archived evidence before replacing a capture directory")
    args = parser.parse_args()
    if args.preserve:
        preserve_directory(ROOT / args.preserve)
        return
    current = generate()
    print(f"Generated reference details for {len(current)} results.")


if __name__ == "__main__":
    main()
