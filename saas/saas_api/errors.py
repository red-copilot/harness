"""Typed API errors and their wire envelope."""

from __future__ import annotations

from typing import Optional


class ApiError(Exception):
    """An explicit API failure with a stable code and HTTP status."""

    def __init__(
        self,
        status_code: int,
        code: str,
        message: str,
        *,
        headers: Optional[dict[str, str]] = None,
    ) -> None:
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message
        self.headers = headers or {}


def invalid_request(message: str) -> ApiError:
    return ApiError(400, "invalid_request", message)


def unauthorized(message: str = "write token is required") -> ApiError:
    return ApiError(401, "unauthorized", message)


def forbidden(message: str) -> ApiError:
    return ApiError(403, "forbidden", message)


def not_found(what: str) -> ApiError:
    return ApiError(404, "not_found", f"{what} not found")


def conflict(code: str, message: str) -> ApiError:
    return ApiError(409, code, message)


def capacity_exhausted(message: str = "run queue is full") -> ApiError:
    return ApiError(
        503,
        "capacity_exhausted",
        message,
        headers={"Retry-After": "1"},
    )
