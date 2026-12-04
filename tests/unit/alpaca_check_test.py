"""Offline credential-check fixtures with dummy values and no external transport."""

import importlib.util
import io
import json
from pathlib import Path
import ssl
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("check_alpaca", ROOT / "scripts/check-alpaca.py")
CHECK = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CHECK)
KEY, SECRET = "AK-dummy-key", "dummy-secret/+="


class AlpacaCheckTests(unittest.TestCase):
    def transport(self, status=200, body=None, error=None):
        requests, reads, factories = [], [], []
        class Connection:
            def __init__(self, host, **kwargs):
                factories.append((host, kwargs)); self.closed = False
            def request(self, method, path, **kwargs):
                requests.append((method, path, kwargs))
                if error: raise error
            def getresponse(self):
                return self
            @property
            def status(self): return status
            def read(self, limit):
                reads.append(limit)
                return (body if body is not None else b'{"snapshots":{"SPY-dummy":{"greeks":{}}}}')[:limit]
            def close(self): self.closed = True
        return Connection, requests, reads, factories

    def test_one_fixed_verified_tls_request_and_no_raw_data_output(self):
        connection, requests, reads, factories = self.transport()
        result, error = CHECK.check_credentials(KEY, SECRET, connection)
        self.assertIsNone(error)
        self.assertEqual(result, {'httpStatus': 200, 'indicativeFeed': True, 'sampleCount': 1})
        self.assertEqual(len(requests), 1)
        self.assertEqual(requests[0][:2], ('GET', '/v1beta1/options/snapshots/SPY?feed=indicative&limit=1'))
        self.assertEqual(requests[0][2]['headers']['APCA-API-SECRET-KEY'], SECRET)
        self.assertEqual(factories[0][0], 'data.alpaca.markets')
        self.assertEqual(factories[0][1]['timeout'], 10)
        self.assertEqual(factories[0][1]['context'].verify_mode, ssl.CERT_REQUIRED)
        self.assertTrue(factories[0][1]['context'].check_hostname)
        self.assertEqual(reads, [1024 * 1024])
        self.assertNotIn(SECRET, json.dumps(result))

        paper_connection, paper_requests, _, _ = self.transport()
        result, error = CHECK.check_credentials('PK-dummy-key', SECRET, paper_connection)
        self.assertIsNone(error)
        self.assertTrue(result['indicativeFeed'])
        self.assertEqual(len(paper_requests), 1)
        self.assertEqual(paper_requests[0][:2], ('GET', CHECK.PATH))
        self.assertEqual(paper_requests[0][2]['headers']['APCA-API-KEY-ID'], 'PK-dummy-key')

    def test_invalid_values_stop_before_transport(self):
        for key, secret in [('', SECRET), (KEY, ''), (KEY, KEY),
                            (KEY, 'secret\nInjected: x'), (' key', SECRET), (KEY, 'a' * 8193)]:
            with self.subTest(key=key):
                factory = unittest.mock.Mock()
                result, error = CHECK.check_credentials(key, secret, factory)
                self.assertIsNotNone(error); factory.assert_not_called()
                self.assertIsNone(result['httpStatus'])

    def test_denials_redirects_and_rate_limits_never_retry_or_read_body(self):
        for status, diagnostic in [(401, 'Invalid'), (403, 'permission'), (429, 'rate limit'), (302, 'redirect')]:
            with self.subTest(status=status):
                connection, requests, reads, _ = self.transport(status, body=SECRET.encode())
                result, error = CHECK.check_credentials(KEY, SECRET, connection)
                self.assertEqual(result, {'httpStatus': status, 'indicativeFeed': False, 'sampleCount': 0})
                self.assertIn(diagnostic, error); self.assertNotIn(SECRET, error)
                self.assertEqual(len(requests), 1); self.assertEqual(reads, [])

    def test_response_bounds_format_empty_feed_and_timeout(self):
        for body, valid in [(b'a' * (CHECK.MAX_BODY + 1), False), (b'not-json', False),
                            (b'{"snapshots":[]}', False), (b'{"snapshots":{"symbol":null}}', False),
                            (b'{"snapshots":{}}', True)]:
            with self.subTest(valid=valid, size=len(body)):
                connection, requests, _, _ = self.transport(body=body)
                result, error = CHECK.check_credentials(KEY, SECRET, connection)
                self.assertEqual(result['indicativeFeed'], valid)
                self.assertEqual(error is None, valid); self.assertEqual(len(requests), 1)
        connection, requests, _, _ = self.transport(error=TimeoutError(SECRET))
        result, error = CHECK.check_credentials(KEY, SECRET, connection)
        self.assertEqual(len(requests), 1); self.assertNotIn(SECRET, error)
        self.assertFalse(result['indicativeFeed'])

    def test_main_only_prints_safe_summary_and_sanitized_failure(self):
        output, errors = io.StringIO(), io.StringIO()
        expected = {'httpStatus': 401, 'indicativeFeed': False, 'sampleCount': 0}
        with patch.object(CHECK, 'check_credentials', return_value=(expected, 'Invalid Alpaca key pair (HTTP 401).')), \
                patch.object(CHECK.signal, 'signal'), patch.object(CHECK.signal, 'alarm') as alarm, \
                patch.object(CHECK.sys, 'stdout', output), patch.object(CHECK.sys, 'stderr', errors):
            self.assertEqual(CHECK.main(), 1)
        self.assertEqual(json.loads(output.getvalue()), expected)
        self.assertNotIn(SECRET, output.getvalue() + errors.getvalue())
        self.assertEqual([call.args for call in alarm.call_args_list], [(10,), (0,)])


if __name__ == '__main__':
    unittest.main()
