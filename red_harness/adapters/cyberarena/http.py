"""Bounded HTTP transport shared by the Cyber Arena clients.

Adapters may import only ``core`` and sibling adapters, so the transport is
``urllib`` plus an injectable callable. Tests pass a fake; production leaves it
alone and gets :func:`urllib_transport`.

Trust notes
-----------
* Every request has a finite timeout and every response body is read through a
  hard byte cap.
* Redirects are refused: a 3xx could move the bearer header to another host.
* Errors carry the HTTP status and the platform's short ``code``/``title``,
  never the request headers, the token, or an unbounded response body.
"""

from __future__ import annotations

import json
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from typing import Any, Callable, Mapping, Optional

from ...core import HarnessError

__all__ = [
    "DEFAULT_TIMEOUT",
    "MAX_RESPONSE_BYTES",
    "Client",
    "PlatformError",
    "Response",
    "Transport",
    "urllib_transport",
]

DEFAULT_TIMEOUT = 30.0

#: A challenge list is the largest document this adapter reads. Anything
#: bigger is a broken or hostile endpoint, not a payload worth buffering.
MAX_RESPONSE_BYTES = 8 << 20  # 8 MiB


@dataclass
class Response:
    status: int
    body: bytes = b""
    headers: Mapping[str, str] = field(default_factory=dict)

    def json(self) -> Any:
        try:
            return json.loads(self.body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError) as err:
            raise HarnessError(f"platform returned invalid JSON: {err}") from err


class PlatformError(HarnessError):
    """A platform call that did not succeed.

    ``status`` is the HTTP status (0 for transport failures) and ``code`` is
    the platform's machine-readable reason when it supplied one. The message is
    bounded and never includes credentials.
    """

    def __init__(self, status: int, code: str, detail: str):
        message = f"cyberarena api: {status} {code}".rstrip()
        if detail:
            message += f": {detail}"
        super().__init__(message)
        self.status = status
        self.code = code
        self.detail = detail


Transport = Callable[[str, str, Mapping[str, str], Optional[bytes], float], Response]


def urllib_transport(
    method: str,
    url: str,
    headers: Mapping[str, str],
    body: Optional[bytes],
    timeout: float,
) -> Response:
    """Perform one request with no redirects and a bounded read."""

    request = urllib.request.Request(url, data=body, method=method)
    for key, value in headers.items():
        request.add_header(key, value)
    opener = urllib.request.build_opener(_NoRedirect())
    try:
        with opener.open(request, timeout=timeout) as response:
            raw = response.read(MAX_RESPONSE_BYTES + 1)
            if len(raw) > MAX_RESPONSE_BYTES:
                raise HarnessError(f"cyberarena api: response exceeds {MAX_RESPONSE_BYTES} bytes")
            return Response(
                status=int(response.status),
                body=raw,
                headers={key.lower(): value for key, value in response.headers.items()},
            )
    except urllib.error.HTTPError as err:
        raw = err.read(MAX_RESPONSE_BYTES) if err.fp is not None else b""
        return Response(
            status=int(err.code),
            body=raw,
            headers={key.lower(): value for key, value in (err.headers or {}).items()},
        )
    except urllib.error.URLError as err:
        raise HarnessError(
            f"cyberarena api: transport error ({type(err.reason).__name__})"
        ) from None
    except TimeoutError:
        raise HarnessError("cyberarena api: request timed out") from None


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(
        self,
        req: urllib.request.Request,
        fp: Any,
        code: int,
        msg: str,
        headers: Any,
        newurl: str,
    ) -> None:
        return None


class Client:
    """One authenticated view of one API plane."""

    def __init__(
        self,
        base_url: str,
        token: str,
        *,
        auth_header: str = "Authorization",
        auth_prefix: str = "Bearer ",
        timeout: float = DEFAULT_TIMEOUT,
        transport: Optional[Transport] = None,
        token_names: Optional[list[str]] = None,
    ) -> None:
        if not token:
            raise HarnessError("cyberarena api: credential is required")
        self.base_url = base_url.rstrip("/")
        self._token = token
        self._auth_header = auth_header
        self._auth_prefix = auth_prefix
        self.timeout = timeout if timeout > 0 else DEFAULT_TIMEOUT
        self._transport: Transport = transport or urllib_transport
        self._token_names = list(token_names or [])

    # -- requests ----------------------------------------------------------
    def request(
        self,
        method: str,
        path: str,
        *,
        query: Optional[Mapping[str, Any]] = None,
        body: Optional[Any] = None,
        timeout: Optional[float] = None,
    ) -> Response:
        url = self.base_url + path
        if query:
            encoded = urllib.parse.urlencode({key: _scalar(value) for key, value in query.items()})
            if encoded:
                url += ("&" if "?" in url else "?") + encoded
        headers = {
            self._auth_header: self._auth_prefix + self._token,
            "Accept": "application/json",
        }
        payload: Optional[bytes] = None
        if body is not None:
            payload = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        response = self._transport(method.upper(), url, headers, payload, timeout or self.timeout)
        if response.status < 200 or response.status >= 300:
            raise self._error(response)
        return response

    def _error(self, response: Response) -> PlatformError:
        code = f"http_{response.status}"
        detail = ""
        try:
            document = json.loads(response.body.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            document = None
        if isinstance(document, dict):
            code = str(document.get("code") or document.get("title") or code)
            raw_detail = document.get("detail") or document.get("message") or ""
            detail = str(raw_detail)
        elif response.body:
            detail = response.body[:120].decode("utf-8", "replace")
        return PlatformError(response.status, code, self._scrub(detail)[:200])

    def _scrub(self, text: str) -> str:
        """Keep credentials out of diagnostics even if the platform echoes one."""

        for name in self._token_names:
            if name:
                text = text.replace(name, "[REDACTED]")
        return text.replace(self._token, "[REDACTED]") if self._token in text else text


def _scalar(value: Any) -> str:
    if isinstance(value, bool):
        return "true" if value else "false"
    return str(value)
