#!/bin/bash
# Use the same parser and validation rules as alert delivery.
set -eu

file="${1:-subscriptions.json}"
if [[ "$file" != /* ]]; then
  file="$PWD/$file"
fi
cd "$(dirname "$0")/.."
exec go run ./cmd/alerter -validate-config -subscriptions "$file"
