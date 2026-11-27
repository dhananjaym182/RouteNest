#!/usr/bin/env bash
# Recursively mirror a single fileset (by relative path) from tree A into tree B,
# preserving only files whose basename appears in the source tree's file list.
# Usage: mirror_fileset.sh A_dir B_dir relative_path1 [relative_path2 ...]
set -euo pipefail
SRC="$1"; DST="$2"; shift 2

# Build a fast lookup table "basename -> full relative path under $SRC" for the
# source tree, restricted to the requested relative paths (which may be dirs).
declare -A BASENAME_TO_REL
while IFS= read -r -d '' rel; do
  bn="$(basename "$rel")"
  BASENAME_TO_REL["$bn"]="$rel"
done < <(cd "$SRC" && find "$@" -type f -print0 | sed "s|^[$SRC]/||")

# Walk the destination tree and replace each file whose basename is present in
# the source set with a hard-linked copy from the canonical source path. Files
# whose basename is absent are left alone.
while IFS= read -r -d '' f; do
  bn="$(basename "$f")"
  src_rel="${BASENAME_TO_REL[$bn]:-}"
  if [ -z "$src_rel" ]; then
    continue
  fi
  src_file="$SRC/$src_rel"
  if [ ! -f "$src_file" ]; then
    echo "WARN: source file missing for $bn: $src_file" >&2
    continue
  fi
  # Hard-link the canonical source over the destination file, preserving inode.
  ln -f "$src_file" "$f"
  echo "mirrored $bn <- $src_rel"
done < <(cd "$DST" && find . -type f -print0)
