The streaming helper uses the distro-maintained libarchive (BSD-style license).
It never extracts paths itself: it opens only inherited fd 3, returns bounded
metadata and chunks to Go, and has a 768 MiB virtual-memory limit per process.
Go validates paths, entry types and sizes, tracks the aggregate expansion and
entry budgets, checks the destination filesystem, and publishes only a completed
directory. No passwords, external archive programs or shell invocations.
ZIP continues to use the standard Go reader; ZIP64 and additional formats use
libarchive. A corrupt non-ZIP stream may abort the whole import.
fixture.c generates synthetic 7z files for integration/load tests.
