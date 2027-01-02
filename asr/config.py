"""Service configuration from environment variables and CLI overrides."""

from __future__ import annotations

import os
from dataclasses import asdict, dataclass
from typing import Mapping

# Defaults tuned on an RTX 4060 Laptop 8 GB (see asr/README.md benchmark table):
# large-v3 + float16 on CUDA gave the best Chinese/English quality and fit in
# ~6.0 GB peak used VRAM; beam 5 costs ~6-18% extra latency over beam 1.
# CPU-only installs should override with ASR_MODEL=small or base (+ ASR_DEVICE=cpu).
DEFAULT_MODEL = "large-v3"
DEFAULT_DEVICE = "auto"
DEFAULT_HOST = "0.0.0.0"
DEFAULT_PORT = 8765
DEFAULT_ENGINE = "whisper"
DEFAULT_BEAM_SIZE = 5

ALLOWED_DEVICES = ("auto", "cpu", "cuda")
ALLOWED_ENGINES = ("whisper", "mock")


@dataclass
class Settings:
    model: str = DEFAULT_MODEL
    device: str = DEFAULT_DEVICE
    compute_type: str | None = None
    engine: str = DEFAULT_ENGINE
    host: str = DEFAULT_HOST
    port: int = DEFAULT_PORT
    beam_size: int = DEFAULT_BEAM_SIZE
    cpu_threads: int = 0

    def __post_init__(self) -> None:
        self.validate()

    def validate(self) -> None:
        if not isinstance(self.model, str) or not self.model.strip():
            raise ValueError("ASR_MODEL must be a non-empty model name or local path")
        self.model = self.model.strip()
        if not isinstance(self.device, str) or self.device.lower() not in ALLOWED_DEVICES:
            raise ValueError(f"ASR_DEVICE must be one of {ALLOWED_DEVICES}, got {self.device!r}")
        self.device = self.device.lower()
        if not isinstance(self.engine, str) or self.engine.lower() not in ALLOWED_ENGINES:
            raise ValueError(f"ASR_ENGINE must be one of {ALLOWED_ENGINES}, got {self.engine!r}")
        self.engine = self.engine.lower()
        if self.compute_type is not None:
            self.compute_type = str(self.compute_type).strip() or None
        if not isinstance(self.host, str) or not self.host.strip():
            raise ValueError("ASR_HOST must be non-empty")
        self.host = self.host.strip()
        try:
            self.port = int(self.port)
        except (TypeError, ValueError) as exc:
            raise ValueError(f"ASR_PORT must be an integer, got {self.port!r}") from exc
        if not (1 <= self.port <= 65535):
            raise ValueError(f"ASR_PORT must be in [1, 65535], got {self.port}")
        try:
            self.beam_size = int(self.beam_size)
            self.cpu_threads = int(self.cpu_threads)
        except (TypeError, ValueError) as exc:
            raise ValueError("ASR_BEAM_SIZE and ASR_CPU_THREADS must be integers") from exc
        if self.beam_size < 1:
            raise ValueError(f"ASR_BEAM_SIZE must be >= 1, got {self.beam_size}")
        if self.cpu_threads < 0:
            raise ValueError(f"ASR_CPU_THREADS must be >= 0, got {self.cpu_threads}")

    @classmethod
    def from_env(cls, env: Mapping[str, str] | None = None) -> "Settings":
        e = os.environ if env is None else env
        compute = e.get("ASR_COMPUTE_TYPE")
        if compute is not None:
            compute = compute.strip() or None
        port_raw = e.get("ASR_PORT", str(DEFAULT_PORT))
        beam_raw = e.get("ASR_BEAM_SIZE", str(DEFAULT_BEAM_SIZE))
        threads_raw = e.get("ASR_CPU_THREADS", "0")
        try:
            port = int(port_raw)
        except ValueError as exc:
            raise ValueError(f"ASR_PORT must be an integer, got {port_raw!r}") from exc
        try:
            beam_size = int(beam_raw)
            cpu_threads = int(threads_raw)
        except ValueError as exc:
            raise ValueError("ASR_BEAM_SIZE and ASR_CPU_THREADS must be integers") from exc
        return cls(
            model=e.get("ASR_MODEL", DEFAULT_MODEL),
            device=e.get("ASR_DEVICE", DEFAULT_DEVICE),
            compute_type=compute,
            engine=e.get("ASR_ENGINE", DEFAULT_ENGINE),
            host=e.get("ASR_HOST", DEFAULT_HOST),
            port=port,
            beam_size=beam_size,
            cpu_threads=cpu_threads,
        )

    def with_overrides(self, **overrides) -> "Settings":
        data = asdict(self)
        for key, value in overrides.items():
            if value is None:
                continue
            if key not in data:
                raise ValueError(f"unknown setting: {key}")
            data[key] = value
        return Settings(**data)
