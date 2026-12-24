#!/bin/sh
# Builds and installs mcspawner on macOS or Linux, and makes the command
# available in new terminals. Safe to run again, which is also how you update.
set -eu
cd "$(dirname "$0")"

if ! command -v go >/dev/null 2>&1; then
  echo "Go isn't installed. Get it from https://go.dev/dl/, open a new terminal, and try again." >&2
  exit 1
fi

bin=$(go env GOBIN)
if [ -z "$bin" ]; then
  gopath=$(go env GOPATH)
  bin=${gopath%%:*}/bin
fi

# Swap the new build in only once it has run, so that a bad one can't replace a
# copy that works.
echo "Building mcspawner..."
mkdir -p "$bin"
new=$bin/mcspawner.new
trap 'rm -f "$new"' EXIT
go build -o "$new" .
if ! "$new" help >/dev/null; then
  echo "The new version doesn't run on this computer, so nothing was changed." >&2
  exit 1
fi
mv -f "$new" "$bin/mcspawner"
echo "Installed to $bin/mcspawner"

case ":$PATH:" in
  *":$bin:"*)
    echo "Run it with: mcspawner"
    exit 0
    ;;
esac

line="export PATH=\"$bin:\$PATH\""
case "${SHELL:-}" in
  */zsh) profile=${ZDOTDIR:-$HOME}/.zshrc ;;
  */bash)
    # macOS terminals read .bash_profile; Linux ones read .bashrc.
    if [ "$(uname)" = Darwin ]; then profile=$HOME/.bash_profile; else profile=$HOME/.bashrc; fi
    ;;
  */fish)
    profile=${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish
    line="fish_add_path \"$bin\""
    ;;
  *) profile=$HOME/.profile ;;
esac

if ! grep -qsF -- "$line" "$profile"; then
  mkdir -p "$(dirname "$profile")"
  printf '\n# Added by the mcspawner installer\n%s\n' "$line" >> "$profile"
  echo "Added $bin to your PATH in $profile"
fi
echo "Open a new terminal, then run: mcspawner"
