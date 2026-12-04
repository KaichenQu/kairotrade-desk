#!/usr/bin/env python3
"""Make one private indicative-feed credential check; never configure the shared app."""

import http.client
import json
import os
import signal
import ssl
import sys


HOST = "data.alpaca.markets"
PATH = "/v1beta1/options/snapshots/SPY?feed=indicative&limit=1"
MAX_BODY = 1024 * 1024


def check_credentials(key_id, secret, connection_factory=http.client.HTTPSConnection):
    result = {"httpStatus": None, "indicativeFeed": False, "sampleCount": 0}
    if not all(isinstance(value, str) and 1 <= len(value) <= 8192 and
               all(33 <= ord(character) <= 126 for character in value) for value in (key_id, secret)):
        return result, "Provide both Alpaca key values without whitespace or control characters."
    if key_id == secret:
        return result, "The key ID and secret must be different values."
    connection = None
    try:
        connection = connection_factory(HOST, timeout=10, context=ssl.create_default_context())
        connection.request("GET", PATH, headers={"APCA-API-KEY-ID": key_id,
                           "APCA-API-SECRET-KEY": secret, "Accept": "application/json"})
        response = connection.getresponse()
        result["httpStatus"] = response.status
        if response.status != 200:
            return result, {401: "Invalid Alpaca key pair (HTTP 401).",
                            403: "Indicative feed permission denied (HTTP 403).",
                            429: "Alpaca rate limit reached (HTTP 429); no retry was made."}.get(
                                response.status, "Alpaca did not accept this check; no redirect or retry was made.")
        # Read at most 1 MiB, even for missing or dishonest Content-Length headers.
        body = response.read(MAX_BODY)
        if len(body) >= MAX_BODY:
            return result, "Alpaca response exceeded the bounded check size."
        payload = json.loads(body)
        snapshots = payload.get("snapshots") if isinstance(payload, dict) else None
        if not isinstance(snapshots, dict) or not all(isinstance(value, dict) for value in snapshots.values()):
            return result, "Alpaca returned an unexpected snapshot format."
        result.update(indicativeFeed=True, sampleCount=len(snapshots))
        return result, None
    except (OSError, http.client.HTTPException, ValueError):
        return result, "Alpaca check failed or timed out; no retry was made."
    finally:
        if connection is not None:
            connection.close()


def main():
    # Bound the whole operation in Actions, in addition to the TLS socket timeout.
    def deadline(_signal, _frame):
        raise TimeoutError("deadline")
    signal.signal(signal.SIGALRM, deadline)
    signal.alarm(10)
    try:
        result, error = check_credentials(os.environ.get("APCA_API_KEY_ID", ""),
                                          os.environ.get("APCA_API_SECRET_KEY", ""))
    finally:
        signal.alarm(0)
    print(json.dumps(result))
    if error:
        print(error, file=sys.stderr)
    return 1 if error else 0


if __name__ == "__main__":
    sys.exit(main())
