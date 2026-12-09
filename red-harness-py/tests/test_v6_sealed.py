"""Sealed text/JSON tests, ported from ``core/v6/sealed_test.go``."""

from __future__ import annotations

import json
import unittest

from red_harness.v6.errors import ValidationError
from red_harness.v6.sealed import (
    NewRedactor,
    RedactedValue,
    SealedJSON,
    SealedText,
    SealJSON,
    SealText,
)


class SealedTest(unittest.TestCase):
    def test_sealed_text_and_json_redact_registered_secrets(self) -> None:
        redactor = NewRedactor("supersecret")
        text = SealText(redactor, "token=supersecret")
        self.assertEqual(text.String(), "token=" + RedactedValue)

        payload = SealJSON(
            redactor,
            b'{"supersecret":"value","flag":"flag{keep}","nested":["supersecret"]}',
        )
        self.assertNotIn(b"supersecret", payload.Bytes())
        self.assertIn(b"flag{keep}", payload.Bytes())
        decoded = json.loads(payload.Bytes())
        self.assertIn(RedactedValue, decoded)

    def test_sealed_values_reject_zero_and_malformed_input(self) -> None:
        with self.assertRaises(ValidationError):
            SealedText().MarshalJSON()
        with self.assertRaises(ValidationError):
            SealedJSON().MarshalJSON()
        with self.assertRaises(ValidationError):
            SealJSON(NewRedactor(), b"{")

    def test_sealed_json_round_trip(self) -> None:
        sealed = SealJSON(NewRedactor("secret"), b'{"b":2,"a":"secret"}')
        data = sealed.MarshalJSON()
        restored = SealedJSON()
        restored.UnmarshalJSON(data)
        self.assertEqual(restored.Bytes(), sealed.Bytes())


if __name__ == "__main__":
    unittest.main()
