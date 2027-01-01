package main

import "strings"

// Apply serving permissions only after checking the upload. For a swap the
// activation lock is already held. In-place keeps existing directories intact.
func servingPermissions(tree publishTree, inPlace bool) string {
	var script strings.Builder
	script.WriteString(`access_for() {
  # Existing paths keep their access. New paths inherit from the nearest
  # existing directory, never from the uploader's umask or local snapshot.
  ref=$1
  while [ ! -e "$ref" ]; do
    [ ! -L "$ref" ] || { echo "Cannot copy permissions from symlink: $ref" >&2; exit 1; }
    if [ "$ref" = "$target" ]; then
      # No site policy exists. Keep the entire new tree owner-only,
      # regardless of the modes used by the transfer.
      if [ "$3" = file ]; then chmod 600 "$2"; else chmod 700 "$2"; fi
      return
    fi
    ref=${ref%/*}
  done
  [ ! -L "$ref" ] || { echo "Cannot copy permissions from symlink: $ref" >&2; exit 1; }
  attrs=$(stat -c '%a %g' "$ref" 2>/dev/null || stat -f '%Lp %g' "$ref")
  mode=${attrs% *}
  group=${attrs##* }
  if [ "$3" = file ]; then
    if [ "$ref" = "$1" ]; then
      mode=$(printf '%o' "$((0$mode & 0666))")
    else
      # Directory search permission allows a server to read a known path
      # even when it cannot list the directory (for example, mode 0711).
      mode=$(printf '%o' "$((0600 | ((0$mode & 0011) << 2)))")
    fi
  elif [ "$ref" != "$1" ] || [ "$3" = newdir ]; then
    mode=$(printf '%o' "$((0700 | (0$mode & 0055)))")
  fi
  if [ "$3" = newdir ]; then mkdir -m 700 "$2"; fi
  if ! chgrp "$group" "$2" || ! chmod "$mode" "$2"; then
    if [ "$3" = newdir ]; then rmdir "$2"; fi
    exit 1
  fi
}
`)
	if !inPlace {
		script.WriteString(`[ ! -L "$target" ] && { [ ! -e "$target" ] || [ -d "$target" ]; } || { echo 'Expected a site directory' >&2; exit 1; }
`)
	}
	for _, dir := range tree.dirs {
		rel := posixSingleQuote(dir)
		script.WriteString("dest=\"$target\"/" + rel + "\n")
		if inPlace {
			script.WriteString(`if [ ! -d "$dest" ]; then
  access_for "${dest%/*}" "$dest" newdir
fi
`)
		} else {
			script.WriteString(`[ ! -L "$dest" ] && { [ ! -e "$dest" ] || [ -d "$dest" ]; } || { echo "Expected a directory: $dest" >&2; exit 1; }
`)
		}
	}
	for _, file := range tree.files {
		rel := posixSingleQuote(file)
		script.WriteString("access_for \"$target\"/" + rel + " \"$stage\"/" + rel + " file\n")
	}
	if !inPlace {
		// Set restrictive modes from the leaves up, opening the stage root last.
		for i := len(tree.dirs) - 1; i >= 0; i-- {
			rel := posixSingleQuote(tree.dirs[i])
			script.WriteString("access_for \"$target\"/" + rel + " \"$stage\"/" + rel + " directory\n")
		}
		script.WriteString("access_for \"$target\" \"$stage\" directory\n")
	}
	return script.String()
}
