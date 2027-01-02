"""CLI entrypoint for the PC-local ASR service.

Run from the repository root:
  uv run --project asr python -m asr.server
or directly as a script:
  uv run --project asr python asr/server.py

Environment variables: ASR_MODEL, ASR_DEVICE, ASR_COMPUTE_TYPE, ASR_HOST,
ASR_PORT, ASR_ENGINE (whisper|mock), ASR_BEAM_SIZE, ASR_CPU_THREADS.
CLI flags override environment variables.
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
    from asr.app import create_app
    from asr.backend import create_backend
    from asr.config import Settings
else:
    from .app import create_app
    from .backend import create_backend
    from .config import Settings


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        description="Zynq Audio Studio PC-local ASR service (faster-whisper)",
    )
    p.add_argument("--host", default=None, help="bind address (default ASR_HOST or 0.0.0.0)")
    p.add_argument("--port", type=int, default=None, help="bind port (default ASR_PORT or 8765)")
    p.add_argument(
        "--model",
        default=None,
        help="Whisper model name (tiny/base/small/medium/large-v3) or local model dir "
        "(default ASR_MODEL or small)",
    )
    p.add_argument(
        "--device",
        default=None,
        choices=["auto", "cpu", "cuda"],
        help="inference device (default ASR_DEVICE or auto)",
    )
    p.add_argument(
        "--compute-type",
        default=None,
        help="ctranslate2 compute type: int8, float16, float32, int8_float16 "
        "(default ASR_COMPUTE_TYPE, else int8 on cpu / float16 on cuda)",
    )
    p.add_argument(
        "--engine",
        default=None,
        choices=["whisper", "mock"],
        help="ASR backend engine (default ASR_ENGINE or whisper)",
    )
    p.add_argument("--beam-size", type=int, default=None, help="Whisper beam size (default 1)")
    p.add_argument("--cpu-threads", type=int, default=None, help="ctranslate2 CPU threads (default auto)")
    return p


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    try:
        settings = Settings.from_env()
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    try:
        settings = settings.with_overrides(
            host=args.host,
            port=args.port,
            model=args.model,
            device=args.device,
            compute_type=args.compute_type,
            engine=args.engine,
            beam_size=args.beam_size,
            cpu_threads=args.cpu_threads,
        )
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    try:
        backend = create_backend(
            engine=settings.engine,
            model=settings.model,
            device=settings.device,
            compute_type=settings.compute_type,
            beam_size=settings.beam_size,
            cpu_threads=settings.cpu_threads,
        )
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2

    app = create_app(backend=backend, settings=settings)
    info = backend.info()
    print(
        f"[asr] engine={info.get('engine')} model={info.get('model')} "
        f"device={info.get('device')} compute_type={info.get('compute_type', '-')} "
        f"listening on http://{settings.host}:{settings.port}",
        flush=True,
    )

    import uvicorn

    uvicorn.run(app, host=settings.host, port=settings.port, log_level="info")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
