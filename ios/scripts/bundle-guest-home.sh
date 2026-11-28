#!/bin/sh
set -eu

site=$1
ios_styles=$2
destination=$3

mkdir -p "$destination"
# Keep the website's markup and stylesheet order. Its network, mouse and theme
# scripts are replaced by the static touch scene and the iPhone's theme control.
sed \
    -e '/<script src="\/static\//d' \
    -e 's|width=device-width, initial-scale=1"|width=device-width, initial-scale=1, viewport-fit=cover"|' \
    -e 's|href="/static/|href="|g' \
    -e 's|href="/"|href="#"|g' \
    -e 's|href="/workspace"|href="vidora-home://sign-in"|g' \
    -e '/<\/head>/i\
  <link rel="stylesheet" href="guest-home.css">
' \
    "$site/home.html" > "$destination/home.html"
cp "$site/app.css" "$site/home.css" "$site/theme.css" "$site/favicon.svg" "$ios_styles" "$destination"
