from __future__ import annotations

import argparse
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from importlib.metadata import version
from pathlib import Path
from typing import Any, Callable

import anthropic as anthropic_sdk
import openai as openai_sdk
from anthropic import Anthropic
from openai import OpenAI


GATEWAY = os.environ.get("PASSPORT_SDK_GATEWAY_URL", "http://127.0.0.1:18080").rstrip("/")
CONTROL = os.environ.get("PASSPORT_SDK_CONTROL_URL", "http://127.0.0.1:18081").rstrip("/")
EXPECTED_DIRECT_VERSIONS = {"openai": "3.5.0", "anthropic": "1.1.0"}


def request_json(method: str, url: str, body: dict[str, Any] | None = None, bearer: str = "") -> dict[str, Any]:
    payload = None if body is None else json.dumps(body).encode("utf-8")
    headers = {"Content-Type": "application/json"}
    if bearer:
        headers["Authorization"] = f"Bearer {bearer}"
    request = urllib.request.Request(url, data=payload, headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            data = response.read()
            return json.loads(data) if data else {}
    except urllib.error.HTTPError as error:
        detail = error.read().decode("utf-8", "replace")
        raise RuntimeError(f"{method} {url} returned {error.code}: {detail}") from error


class SmokeReport:
    def __init__(self) -> None:
        self.started_at = datetime.now(timezone.utc)
        self.checks: list[dict[str, Any]] = []
        self.request_ids: list[str] = []

    def check(self, name: str, action: Callable[[], Any]) -> Any:
        started = time.perf_counter()
        try:
            result = action()
        except Exception as error:
            self.checks.append(
                {
                    "name": name,
                    "status": "failed",
                    "duration_ms": round((time.perf_counter() - started) * 1000, 2),
                    "error_type": type(error).__name__,
                    "error": redact_error(str(error)),
                }
            )
            raise
        self.checks.append(
            {
                "name": name,
                "status": "passed",
                "duration_ms": round((time.perf_counter() - started) * 1000, 2),
            }
        )
        return result

    def add_request_id(self, request_id: str) -> None:
        require(bool(request_id), "SDK response did not include an id")
        self.request_ids.append(request_id)

    def payload(self, relay_revoked: bool, fatal_error: BaseException | None = None) -> dict[str, Any]:
        finished_at = datetime.now(timezone.utc)
        failed = sum(check["status"] == "failed" for check in self.checks)
        return {
            "schema_version": 1,
            "suite": "official-sdk-smoke",
            "status": "failed" if fatal_error or failed else "passed",
            "started_at": self.started_at.isoformat(),
            "finished_at": finished_at.isoformat(),
            "duration_ms": round((finished_at - self.started_at).total_seconds() * 1000, 2),
            "gateway_url": GATEWAY,
            "control_url": CONTROL,
            "python": sys.version.split()[0],
            "sdk_versions": {name: version(name) for name in EXPECTED_DIRECT_VERSIONS},
            "protocols": ["openai-responses", "openai-chat-completions", "anthropic-messages"],
            "modes": ["non-stream", "stream"],
            "request_count": len(self.request_ids),
            "request_ids": self.request_ids,
            "relay_key_revoked": relay_revoked,
            "checks": self.checks,
            "fatal_error": None
            if fatal_error is None
            else {"type": type(fatal_error).__name__, "message": redact_error(str(fatal_error))},
        }


def redact_error(message: str) -> str:
    # Do not persist request credentials if an HTTP client ever includes headers in an exception.
    message = re.sub(
        r"(?im)^(\s*(?:authorization|x-api-key|api-key)\s*:)[^\r\n]*",
        r"\1 [REDACTED]",
        message,
    )
    return message[:2000]


def require(condition: bool, message: str) -> None:
    if not condition:
        raise AssertionError(message)


def check_versions() -> None:
    actual = {name: version(name) for name in EXPECTED_DIRECT_VERSIONS}
    require(actual == EXPECTED_DIRECT_VERSIONS, f"SDK version drift: expected {EXPECTED_DIRECT_VERSIONS}, got {actual}")


def check_receipt(session_token: str, request_id: str) -> None:
    receipt = request_json("GET", f"{CONTROL}/api/receipts/{request_id}", bearer=session_token)
    require(receipt.get("request_id") == request_id, "receipt request_id mismatch")
    require(receipt.get("status") == "succeeded", f"receipt is not succeeded: {receipt.get('status')}")
    require(receipt.get("model_alias") == "smart-auto", "receipt did not preserve the stable model alias")
    require(receipt.get("cost_microunits") == 0, "strict free-only smoke produced a non-zero cost")
    require(bool(receipt.get("tenant_id")) and bool(receipt.get("user_id")), "receipt owner is incomplete")
    serialized = json.dumps(receipt).lower()
    for forbidden in ("authorization", "x-api-key", "api_key", "relay_secret"):
        require(forbidden not in serialized, f"receipt exposed forbidden field: {forbidden}")


def check_openai_models(client: OpenAI) -> None:
    models = client.models.list()
    ids = {item.id for item in models.data}
    require("smart-auto" in ids, "OpenAI SDK models list omitted smart-auto")


def openai_responses_nonstream(client: OpenAI, report: SmokeReport) -> None:
    response = client.responses.create(model="smart-auto", input="official SDK responses non-stream smoke")
    report.add_request_id(response.id)
    require(response.object == "response", "Responses object type mismatch")
    require(response.status == "completed", "Responses status mismatch")
    require(response.model == "smart-auto", "Responses model alias mismatch")
    require(bool(response.output_text), "Responses output_text is empty")
    require(response.usage is not None, "Responses usage is missing")


def openai_responses_stream(client: OpenAI, report: SmokeReport) -> None:
    events = list(client.responses.create(model="smart-auto", input="official SDK responses stream smoke", stream=True))
    event_types = [event.type for event in events]
    require(event_types[0] == "response.created", "Responses stream did not begin with response.created")
    require(event_types[-1] == "response.completed", "Responses stream did not end with response.completed")
    require("response.output_text.delta" in event_types, "Responses stream emitted no text delta")
    completed = events[-1]
    require(completed.response.status == "completed", "Responses completed event status mismatch")
    report.add_request_id(completed.response.id)


def openai_chat_nonstream(client: OpenAI, report: SmokeReport) -> None:
    response = client.chat.completions.create(
        model="smart-auto", messages=[{"role": "user", "content": "official SDK chat non-stream smoke"}]
    )
    report.add_request_id(response.id)
    require(response.object == "chat.completion", "Chat object type mismatch")
    require(response.model == "smart-auto", "Chat model alias mismatch")
    require(response.choices[0].finish_reason == "stop", "Chat finish_reason mismatch")
    require(bool(response.choices[0].message.content), "Chat message content is empty")


def openai_chat_stream(client: OpenAI, report: SmokeReport) -> None:
    chunks = list(
        client.chat.completions.create(
            model="smart-auto",
            messages=[{"role": "user", "content": "official SDK chat stream smoke"}],
            stream=True,
        )
    )
    require(bool(chunks), "Chat stream emitted no chunks")
    request_ids = {chunk.id for chunk in chunks}
    require(len(request_ids) == 1, "Chat stream chunk ids are inconsistent")
    report.add_request_id(next(iter(request_ids)))
    text = "".join(chunk.choices[0].delta.content or "" for chunk in chunks if chunk.choices)
    require(bool(text), "Chat stream emitted no text")
    require(chunks[-1].choices[0].finish_reason == "stop", "Chat stream finish_reason mismatch")


def anthropic_nonstream(client: Anthropic, report: SmokeReport) -> None:
    message = client.messages.create(
        model="smart-auto",
        max_tokens=64,
        messages=[{"role": "user", "content": "official SDK messages non-stream smoke"}],
    )
    report.add_request_id(message.id)
    require(message.type == "message" and message.role == "assistant", "Anthropic message envelope mismatch")
    require(message.model == "smart-auto", "Anthropic model alias mismatch")
    require(message.stop_reason == "end_turn", "Anthropic stop_reason mismatch")
    require(bool(message.content) and message.content[0].type == "text", "Anthropic text content is missing")
    require(message.usage.input_tokens >= 0 and message.usage.output_tokens >= 0, "Anthropic usage is invalid")


def anthropic_stream(client: Anthropic, report: SmokeReport) -> None:
    events = list(
        client.messages.create(
            model="smart-auto",
            max_tokens=64,
            messages=[{"role": "user", "content": "official SDK messages stream smoke"}],
            stream=True,
        )
    )
    event_types = [event.type for event in events]
    require(event_types[0] == "message_start", "Anthropic stream did not begin with message_start")
    require(event_types[-1] == "message_stop", "Anthropic stream did not end with message_stop")
    require("content_block_delta" in event_types, "Anthropic stream emitted no content delta")
    start = events[0]
    report.add_request_id(start.message.id)
    require(start.message.model == "smart-auto", "Anthropic stream model alias mismatch")


def check_openai_auth_error() -> None:
    client = OpenAI(base_url=f"{GATEWAY}/v1", api_key="tp_invalid_sdk_smoke", timeout=15.0, max_retries=0)
    try:
        client.models.list()
    except openai_sdk.AuthenticationError as error:
        require(error.status_code == 401, "OpenAI AuthenticationError status is not 401")
        return
    raise AssertionError("OpenAI SDK accepted an invalid Relay Key")


def check_anthropic_auth_error() -> None:
    client = Anthropic(base_url=GATEWAY, api_key="tp_invalid_sdk_smoke", timeout=15.0, max_retries=0)
    try:
        client.messages.create(
            model="smart-auto", max_tokens=8, messages=[{"role": "user", "content": "invalid key smoke"}]
        )
    except anthropic_sdk.AuthenticationError as error:
        require(error.status_code == 401, "Anthropic AuthenticationError status is not 401")
        return
    raise AssertionError("Anthropic SDK accepted an invalid Relay Key")


def write_report(output_dir: Path, payload: dict[str, Any]) -> Path:
    output_dir.mkdir(parents=True, exist_ok=True)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    report_path = output_dir / f"official-sdk-smoke-{stamp}.json"
    data = json.dumps(payload, indent=2, sort_keys=True) + "\n"
    report_path.write_text(data, encoding="utf-8")
    (output_dir / "latest.json").write_text(data, encoding="utf-8")
    return report_path


def run(output_dir: Path) -> int:
    report = SmokeReport()
    session_token = ""
    relay_id = ""
    relay_secret = ""
    relay_revoked = False
    fatal_error: BaseException | None = None
    try:
        report.check("locked SDK versions", check_versions)
        session = report.check(
            "create owner session", lambda: request_json("POST", f"{CONTROL}/api/auth/session", {"role": "owner"})
        )
        session_token = session["token"]
        relay = report.check(
            "create one-time Relay Key",
            lambda: request_json(
                "POST", f"{CONTROL}/api/relay-keys", {"name": "official-sdk-smoke"}, session_token
            ),
        )
        relay_id = relay["relay_key"]["id"]
        relay_secret = relay["secret"]

        openai = OpenAI(base_url=f"{GATEWAY}/v1", api_key=relay_secret, timeout=40.0, max_retries=0)
        anthropic = Anthropic(base_url=GATEWAY, api_key=relay_secret, timeout=40.0, max_retries=0)
        report.check("OpenAI models list", lambda: check_openai_models(openai))
        report.check("OpenAI Responses non-stream", lambda: openai_responses_nonstream(openai, report))
        report.check("OpenAI Responses stream", lambda: openai_responses_stream(openai, report))
        report.check("OpenAI Chat Completions non-stream", lambda: openai_chat_nonstream(openai, report))
        report.check("OpenAI Chat Completions stream", lambda: openai_chat_stream(openai, report))
        report.check("Anthropic Messages non-stream", lambda: anthropic_nonstream(anthropic, report))
        report.check("Anthropic Messages stream", lambda: anthropic_stream(anthropic, report))
        require(len(set(report.request_ids)) == 6, "SDK calls did not produce six unique request ids")
        for request_id in report.request_ids:
            report.check(f"receipt {request_id}", lambda request_id=request_id: check_receipt(session_token, request_id))
        report.check("OpenAI invalid-key error", check_openai_auth_error)
        report.check("Anthropic invalid-key error", check_anthropic_auth_error)
        report.check(
            "revoke Relay Key",
            lambda: request_json("DELETE", f"{CONTROL}/api/relay-keys/{relay_id}", bearer=session_token),
        )
        relay_revoked = True
        report.check("revoked Relay Key rejected", lambda: check_revoked_key(relay_secret))
    except BaseException as error:
        fatal_error = error
    finally:
        if relay_id and session_token and not relay_revoked:
            try:
                request_json("DELETE", f"{CONTROL}/api/relay-keys/{relay_id}", bearer=session_token)
                relay_revoked = True
            except Exception as cleanup_error:
                print(f"Relay Key cleanup failed: {redact_error(str(cleanup_error))}", file=sys.stderr)
        relay_secret = ""

    report_path = write_report(output_dir, report.payload(relay_revoked, fatal_error))
    if fatal_error:
        print(f"Official SDK smoke failed: {type(fatal_error).__name__}: {redact_error(str(fatal_error))}", file=sys.stderr)
        print(f"Report: {report_path}", file=sys.stderr)
        return 1
    print(
        "Official SDK smoke passed: 3 protocols, non-stream + stream, 6 receipts, auth errors, and revocation."
    )
    print(f"Report: {report_path}")
    return 0


def check_revoked_key(relay_secret: str) -> None:
    client = OpenAI(base_url=f"{GATEWAY}/v1", api_key=relay_secret, timeout=15.0, max_retries=0)
    try:
        client.models.list()
    except openai_sdk.AuthenticationError as error:
        require(error.status_code == 401, "revoked Relay Key did not return 401")
        return
    raise AssertionError("revoked Relay Key remained usable")


def main() -> int:
    parser = argparse.ArgumentParser(description="Official OpenAI and Anthropic SDK compatibility smoke")
    parser.add_argument(
        "--output-dir",
        type=Path,
        default=Path(__file__).resolve().parents[2] / "output" / "sdk",
    )
    args = parser.parse_args()
    return run(args.output_dir)


if __name__ == "__main__":
    raise SystemExit(main())
