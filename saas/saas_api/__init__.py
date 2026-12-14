"""Lightweight SaaS control plane for Red Harness.

This package is a composition root that lives beside ``red_harness`` (never
inside it). It exposes a FastAPI read/control surface and serves a React SPA.
All Run writes still go through the single-writer kernel ``Runner`` and the
``V5Store`` lease; the API never appends journal records directly.
"""

from __future__ import annotations

__version__ = "0.1.0"

__all__ = ["__version__"]
