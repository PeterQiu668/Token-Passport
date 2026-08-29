from __future__ import annotations

import json
import tempfile
import unittest
from pathlib import Path

from official_sdk_smoke import redact_error, write_report


class OfficialSDKSmokeUnitTests(unittest.TestCase):
    def test_redact_error_removes_credential_headers(self) -> None:
        message = "request failed\nAuthorization: Bearer tp_private\nx-api-key: private-two\nAPI-Key: private-three"
        redacted = redact_error(message)
        self.assertNotIn("tp_private", redacted)
        self.assertNotIn("private-two", redacted)
        self.assertNotIn("private-three", redacted)
        self.assertEqual(redacted.count("[REDACTED]"), 3)

    def test_report_writer_does_not_add_credentials(self) -> None:
        payload = {"status": "passed", "relay_key_revoked": True, "checks": []}
        with tempfile.TemporaryDirectory() as directory:
            report = write_report(Path(directory), payload)
            self.assertEqual(json.loads(report.read_text(encoding="utf-8")), payload)
            self.assertEqual(json.loads((Path(directory) / "latest.json").read_text(encoding="utf-8")), payload)


if __name__ == "__main__":
    unittest.main()
