#!/bin/sh
# Optional generator. Requires an authenticated CLI and may incur model costs.
set -eu
exec codex exec --ephemeral --sandbox read-only --skip-git-repo-check --color never -
