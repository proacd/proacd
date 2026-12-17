#!/usr/bin/env bash
# Renders the logo files from the SVG sources in docs/assets with rsvg-convert (brew install librsvg),
# and copies the ones the web UI serves to web/public. Run it after changing an SVG.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="${root}/docs/assets"
pub="${root}/web/public"
command -v rsvg-convert >/dev/null || { echo "error: rsvg-convert is not installed (brew install librsvg)" >&2; exit 1; }

png() { rsvg-convert -w "$2" -h "${3:-$2}" "${src}/$1.svg" -o "$4"; }

# Launcher icons: full-bleed, for the stores and for operating systems that round the corners themselves.
png app-icon 1024 1024 "${src}/app-icon-1024.png"
png app-icon 512 512 "${src}/app-icon-512.png"
# The same icon with rounded corners and a margin, for the places that show it as it is.
png app-icon-rounded 1024 1024 "${src}/app-icon-rounded-1024.png"
# GitHub: Settings > General > Social preview (1280x640).
png social-preview 1280 640 "${src}/social-preview.png"

# The web UI: favicon, installable app icons and the Apple home screen icon (Apple wants it opaque and square).
cp "${src}/logo.svg" "${pub}/favicon.svg"
png app-icon 192 192 "${pub}/icon-192.png"
png app-icon 512 512 "${pub}/icon-512.png"
png app-icon 180 180 "${pub}/apple-touch-icon.png"
png app-icon-rounded 512 512 "${pub}/icon-512-rounded.png"
echo "Icons written to ${src} and ${pub}"
