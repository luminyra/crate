#!/bin/sh
# Writes the local configuration that compose.yaml runs crate with, once:
# crate.local.toml, a copy of crate.toml with fresh secrets, and the same secrets
# for the services around it: postgres-password, s3.local.json for SeaweedFS and
# imgproxy.local.env. An existing crate.local.toml is kept; a new one stops make
# dev until the console's app is filled in.
set -eu

cd "$(dirname "$0")"
if [ -e crate.local.toml ]; then
    echo "deploy/crate.local.toml exists; keeping it"
    exit 0
fi

trap 'rm -f crate.local.toml.tmp' EXIT
umask 077
password=$(openssl rand -hex 24)
s3=$(openssl rand -hex 24)
key=$(openssl rand -hex 32)
salt=$(openssl rand -hex 32)
secrets=$(openssl rand -base64 32)
awk -v password="$password" -v s3="$s3" -v key="$key" -v salt="$salt" -v secrets="$secrets" '
/^\[/                                          { section = $1 }
section == "[secrets]" && /^key = /            { print "key = \"" secrets "\""; next }
section == "[database]" && /^password = /      { print "password = \"" password "\""; next }
section == "[storage]" && /^secret_access_key/ { print "secret_access_key = \"" s3 "\""; next }
section == "[imgproxy]" && /^url = /           { print "url = \"http://localhost:8082\""; next }
section == "[imgproxy]" && /^key = /           { print "key = \"" key "\""; next }
section == "[imgproxy]" && /^salt = /          { print "salt = \"" salt "\""; next }
{ print }
' crate.toml > crate.local.toml.tmp
printf '%s\n' "$password" > postgres-password
cat > s3.local.json <<JSON
{"identities": [{"name": "crate", "credentials": [{"accessKey": "crate", "secretKey": "$s3"}], "actions": ["Admin", "Read", "Write", "List", "Tagging"]}]}
JSON
cat > imgproxy.local.env <<ENV
IMGPROXY_KEY=$key
IMGPROXY_SALT=$salt
AWS_ACCESS_KEY_ID=crate
AWS_SECRET_ACCESS_KEY=$s3
ENV
# The containers read them as users of their own.
chmod 644 crate.local.toml.tmp postgres-password s3.local.json
mv crate.local.toml.tmp crate.local.toml
echo "wrote deploy/crate.local.toml and the secrets of the services around it: fill in console.app and cors_origins, then run make dev again" >&2
exit 1
