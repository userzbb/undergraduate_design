"""Windows CUDA/cuDNN DLL discovery and registration for pip `nvidia-*` wheels.

ctranslate2's CUDA backend loads `cublas64_12.dll` / `cublasLt64_12.dll` (CUDA 12)
and the cuDNN 9 DLLs at model creation time. On Windows these live inside the
`nvidia` namespace packages installed by the optional `gpu` extra:

  <site-packages>/nvidia/cublas/bin/
  <site-packages>/nvidia/cudnn/bin/
  <site-packages>/nvidia/cuda_nvrtc/bin/

Registering those directories with `os.add_dll_directory` (handles kept alive) and
prepending them to `PATH` before ctranslate2/faster-whisper loads the model makes
CUDA inference work without a system-wide CUDA toolkit install.
"""

from __future__ import annotations

import os
import sys
import sysconfig
from pathlib import Path

# Relative to <site-packages>/nvidia/; Windows wheels place DLLs in bin/.
NVIDIA_DLL_SUBDIRS = ("cublas/bin", "cudnn/bin", "cuda_runtime/bin", "cuda_nvrtc/bin")

_DLL_HANDLES: list = []  # keep os.add_dll_directory handles alive for the process
_REGISTERED: list[str] = []
_REGISTERED_KEYS: set[str] = set()


def candidate_site_dirs() -> list[Path]:
    """Site-packages directories that may contain the `nvidia` namespace packages."""
    dirs: list[Path] = []
    seen: set[str] = set()

    def add(p: Path) -> None:
        try:
            key = str(p.resolve()).lower()
        except OSError:
            key = str(p).lower()
        if key not in seen and p.is_dir():
            seen.add(key)
            dirs.append(p)

    for key in ("purelib", "platlib"):
        try:
            raw = sysconfig.get_paths().get(key)
        except Exception:
            raw = None
        if raw:
            add(Path(raw))
    for entry in sys.path:
        if not entry:
            continue
        p = Path(entry)
        if p.name.lower() in ("site-packages", "dist-packages"):
            add(p)
    return dirs


def find_cuda_dll_dirs(site_dirs=None) -> list[str]:
    """Find directories containing CUDA/cuDNN DLLs (nvidia pip wheels + CUDA_PATH)."""
    roots = [Path(p) for p in (site_dirs if site_dirs is not None else candidate_site_dirs())]
    found: list[str] = []
    seen: set[str] = set()

    def add_if_dlls(d: Path) -> None:
        if not d.is_dir():
            return
        if not any(d.glob("*.dll")):
            return
        key = str(d.resolve()).lower()
        if key not in seen:
            seen.add(key)
            found.append(str(d.resolve()))

    for root in roots:
        for sub in NVIDIA_DLL_SUBDIRS:
            add_if_dlls(root / "nvidia" / sub)

    cuda_path = os.environ.get("CUDA_PATH")
    if cuda_path:
        add_if_dlls(Path(cuda_path) / "bin")
    return found


def register_cuda_dll_dirs(dirs) -> list[str]:
    """Register DLL directories on Windows (idempotent). Returns all registered dirs."""
    for raw in dirs:
        d = str(Path(raw).resolve())
        key = d.lower()
        if key in _REGISTERED_KEYS:
            continue
        if not Path(d).is_dir():
            continue
        _REGISTERED_KEYS.add(key)
        _REGISTERED.append(d)
        if os.name == "nt":
            try:
                _DLL_HANDLES.append(os.add_dll_directory(d))
            except (AttributeError, OSError):
                pass
            os.environ["PATH"] = d + os.pathsep + os.environ.get("PATH", "")
    return list(_REGISTERED)


def configure_cuda_runtime(site_dirs=None) -> list[str]:
    """Discover and register CUDA DLL directories; called before loading a CUDA model."""
    found = find_cuda_dll_dirs(site_dirs)
    return register_cuda_dll_dirs(found)


def registered_cuda_dll_dirs() -> list[str]:
    return list(_REGISTERED)
