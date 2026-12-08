import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
BINARY = os.environ.get("TELL_LSP_BINARY", "tell-lsp")
URI = "file:///test.tell"


def frame(message):
    body = json.dumps(message, ensure_ascii=False).encode("utf-8")
    return b"Content-Length: %d\r\n\r\n" % len(body) + body


def messages(data):
    result = []
    while data:
        header, data = data.split(b"\r\n\r\n", 1)
        length = int(header.split(b":", 1)[1])
        result.append(json.loads(data[:length]))
        data = data[length:]
    return result


class LanguageServerTests(unittest.TestCase):
    def exchange(self, requests, extra_env=None):
        lifecycle = [
            {"id": 1, "method": "initialize", "params": {}},
            {"method": "initialized", "params": {}},
            *requests,
            {"id": 3, "method": "shutdown"},
            {"method": "exit"},
        ]
        process = subprocess.run(
            [BINARY],
            input=b"".join(frame({"jsonrpc": "2.0", **request}) for request in lifecycle),
            capture_output=True,
            check=True,
            timeout=15,
            env={**os.environ, "TELL_LSP_COMPILER": "/nonexistent/tellc", **(extra_env or {})},
        )
        self.assertEqual(process.stderr, b"")
        return messages(process.stdout)

    def diagnostics(self, source):
        responses = self.exchange([
            {"method": "textDocument/didOpen", "params": {"textDocument": {"uri": URI, "text": source}}},
        ])
        return responses[1]["params"]["diagnostics"]

    def test_tellc_objects_and_type_errors(self):
        self.assertEqual(self.diagnostics((ROOT / "TellC/examples/objects.tell").read_text()), [])
        for fixture, expected in [("private_field", "field 'secret' is private"),
                                  ("argument_type", "expected 'number', got 'text'"),
                                  ("return_type", "expected 'number', got 'text'"),
                                  ("missing_return", "function must return a value on every path")]:
            with self.subTest(fixture=fixture):
                source = (ROOT / "TellC/tests/fixtures" / (fixture + ".tell")).read_text()
                self.assertIn(expected, self.diagnostics(source)[0]["message"])

    def test_stdio_lifecycle_and_live_diagnostics(self):
        responses = self.exchange([
            {"method": "textDocument/didOpen", "params": {"textDocument": {"uri": URI, "text": "let number age be", "version": 1}}},
            {"id": "completion", "method": "textDocument/completion", "params": {}},
            {"method": "textDocument/didChange", "params": {"textDocument": {"uri": URI, "version": 2}, "contentChanges": [{"text": "let number age be 3"}]}},
            {"method": "textDocument/didClose", "params": {"textDocument": {"uri": URI}}},
            {"id": 2, "method": "textDocument/hover", "params": {}},
        ])
        self.assertEqual(responses[0]["result"]["capabilities"]["textDocumentSync"]["change"], 1)
        self.assertIn("expected expression", responses[1]["params"]["diagnostics"][0]["message"])
        self.assertEqual(responses[1]["params"]["version"], 1)
        self.assertEqual(responses[2]["id"], "completion")
        self.assertIn("object", [item["label"] for item in responses[2]["result"]])
        self.assertEqual(responses[3]["params"]["diagnostics"], [])
        self.assertEqual(responses[3]["params"]["version"], 2)
        self.assertEqual(responses[4]["params"]["diagnostics"], [])
        self.assertIsNone(responses[5]["result"])
        self.assertIsNone(responses[6]["result"])

    def test_utf8_compiler_column_converts_to_utf16(self):
        result = self.diagnostics('say "ok"\r\nsay "😀" +\r\n')
        self.assertEqual(result[0]["range"], {
            "start": {"line": 1, "character": 10},
            "end": {"line": 1, "character": 10},
        })




    def test_foreign_xray_completion_and_hover(self):
        if os.name == "nt":
            self.skipTest("the fake tell executable in this test uses a POSIX shell script")
        with tempfile.TemporaryDirectory() as directory:
            fake_tell = Path(directory) / "tell-xray"
            fake_tell.write_text(
                "#!/bin/sh\n"
                "cat <<'JSON'\n"
                '{"v":1,"imports":[{"alias":"stats","library":"python","module":"statistics",'
                '"runtime_status":"ready","exports":[{"name":"mean",'
                '"parameters":[{"name":"values","type":"list of number","confidence":"declared"}],'
                '"return_type":"number","return_confidence":"declared","confidence":"declared",'
                '"docstring":"Calculate the arithmetic mean."}]}]}\n'
                "JSON\n",
                encoding="utf-8",
            )
            fake_tell.chmod(0o755)
            source = (
                "Use the Python library called statistics as stats.\n"
                "Say stats.\n"
            )
            responses = self.exchange([
                {"method": "textDocument/didOpen", "params": {"textDocument": {
                    "uri": URI, "text": source, "version": 1}}},
                {"id": "foreign-completion", "method": "textDocument/completion", "params": {
                    "textDocument": {"uri": URI}, "position": {"line": 1, "character": 10}}},
                {"method": "textDocument/didChange", "params": {
                    "textDocument": {"uri": URI, "version": 2},
                    "contentChanges": [{"text": source.replace("Say stats.", "Say stats.mean([12]).") }]}},
                {"id": "foreign-hover", "method": "textDocument/hover", "params": {
                    "textDocument": {"uri": URI}, "position": {"line": 1, "character": 11}}},
            ], extra_env={"TELL_XRAY_EXECUTABLE": str(fake_tell)})
            completion = next(message for message in responses if message.get("id") == "foreign-completion")
            labels = [item["label"] for item in completion["result"]]
            self.assertIn("object", labels)
            self.assertIn("mean", labels)
            mean = next(item for item in completion["result"] if item["label"] == "mean")
            self.assertIn("mean(values: list of number) -> number [declared]", mean["detail"])
            self.assertEqual(mean["insertText"], "mean(${1:values})")
            hover = next(message for message in responses if message.get("id") == "foreign-hover")
            self.assertIn("mean(values: list of number) -> number [declared]",
                          hover["result"]["contents"]["value"])
            self.assertIn("Calculate the arithmetic mean.", hover["result"]["contents"]["value"])

    def test_foreign_signature_help_and_async_arity_warnings(self):
        if os.name == "nt":
            self.skipTest("the fake tell executable in this test uses a POSIX shell script")
        with tempfile.TemporaryDirectory() as directory:
            fake_tell = Path(directory) / "tell-xray"
            fake_tell.write_text(
                "#!/bin/sh\\n"
                "cat <<'JSON'\\n"
                '{"v":1,"imports":[{"alias":"stats","library":"python","module":"statistics",'
                '"runtime_status":"ready","exports":[{"name":"mean",'
                '"parameters":[{"name":"values","type":"list of number","confidence":"declared"}],'
                '"return_type":"number","return_confidence":"declared","confidence":"declared",'
                '"docstring":"Calculate the arithmetic mean."}]}]}\\n'
                "JSON\\n",
                encoding="utf-8",
            )
            fake_tell.chmod(0o755)
            source = (
                "Use the Python library called statistics as stats.\\n"
                "Say stats.mean([12], 3).\\n"
            )
            responses = self.exchange([
                {"method": "textDocument/didOpen", "params": {"textDocument": {
                    "uri": URI, "text": source, "version": 1}}},
                {"id": "foreign-signature", "method": "textDocument/signatureHelp", "params": {
                    "textDocument": {"uri": URI}, "position": {"line": 1, "character": 17}}},
                {"id": "foreign-hover", "method": "textDocument/hover", "params": {
                    "textDocument": {"uri": URI}, "position": {"line": 1, "character": 11}}},
            ], extra_env={"TELL_XRAY_EXECUTABLE": str(fake_tell)})

            initialized = next(message for message in responses if message.get("id") == 1)
            self.assertIn("signatureHelpProvider",
                          initialized["result"]["capabilities"])
            signature = next(message for message in responses if message.get("id") == "foreign-signature")
            self.assertEqual(signature["result"]["activeParameter"], 0)
            self.assertIn("mean(values: list of number) -> number [declared]",
                          signature["result"]["signatures"][0]["label"])
            warning_messages = [
                diagnostic["message"]
                for message in responses
                if message.get("method") == "textDocument/publishDiagnostics"
                for diagnostic in message.get("params", {}).get("diagnostics", [])
                if diagnostic.get("source") == "tell-xray"
            ]
            self.assertTrue(
                any("stats.mean expects 1 argument(s), got 2" in message for message in warning_messages),
                warning_messages,
            )


if __name__ == "__main__":
    unittest.main()
