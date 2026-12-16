#!/usr/bin/env bash
# Create the RustFS bucket for tlog firmware and a user that can only use that bucket.
# Anyone may download an object by its URL; nobody anonymous may list or write.
#
# Asks for everything, including the root credentials, which are kept in this
# process's environment only. Safe to re-run.
#
# Requires the RustFS CLI `rc`: brew install rustfs-cli
set -euo pipefail

for cmd in rc python3 curl openssl; do
  command -v "$cmd" >/dev/null 2>&1 || {
    echo "$cmd not found.$([ "$cmd" = rc ] && echo " Install it: brew install rustfs-cli")" >&2
    exit 1
  }
done
[ -t 0 ] || { echo "Run this in a terminal: it asks for the root password." >&2; exit 1; }

ask() { # ask VAR "prompt" [default]
  local value
  read -r -p "$2${3:+ [$3]}: " value
  printf -v "$1" '%s' "${value:-${3:-}}"
}

ask ENDPOINT "RustFS endpoint (e.g. https://s3.example.com)"
ENDPOINT="${ENDPOINT%/}"
[[ "$ENDPOINT" =~ ^https?://[^/@]+$ ]] || { echo "Need http(s)://host[:port], without a path." >&2; exit 1; }
ask ROOT_USER "Root user"
read -r -s -p "Root password: " ROOT_PASSWORD
echo
[ -n "$ROOT_USER" ] && [ -n "$ROOT_PASSWORD" ] || { echo "Root user and password are required." >&2; exit 1; }
ask BUCKET "Bucket" tlog-firmware
[[ "$BUCKET" =~ ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$ ]] || { echo "Invalid bucket name." >&2; exit 1; }
ask BUCKET_USER "Bucket user" "${BUCKET}-app"
read -r -s -p "Bucket user password (empty = random for a new user, unchanged for an existing one): " BUCKET_PASSWORD
echo
if [ -n "$BUCKET_PASSWORD" ] && [ "${#BUCKET_PASSWORD}" -lt 8 ]; then
  echo "The password needs at least 8 characters." >&2
  exit 1
fi

# rc reads an alias from RC_HOST_<name>, so no credential is written to its config
# file or passed as an argument here.
rc_host() { # rc_host access secret
  ENDPOINT="$ENDPOINT" ACCESS="$1" SECRET="$2" python3 -I -c '
import os, urllib.parse as u
scheme, host = os.environ["ENDPOINT"].split("://")
q = lambda k: u.quote(os.environ[k], safe="")
print(scheme + "://" + q("ACCESS") + ":" + q("SECRET") + "@" + host)'
}
RC_HOST_tlogroot="$(rc_host "$ROOT_USER" "$ROOT_PASSWORD")"
export RC_HOST_tlogroot
unset ROOT_PASSWORD

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# Fails early on a wrong endpoint or password.
rc ls tlogroot >/dev/null

echo "==> bucket: $BUCKET"
if rc bucket list "tlogroot/$BUCKET" >/dev/null 2>&1; then
  echo "    already exists. Its anonymous policy will be REPLACED with public download."
  ask CONFIRM "    Type the bucket name to continue"
  [ "$CONFIRM" = "$BUCKET" ] || { echo "Stopped, nothing changed." >&2; exit 1; }
else
  rc bucket create "tlogroot/$BUCKET"
fi

echo "==> public download (GetObject only)"
# Not `rc anonymous set download`: that preset also lets anyone list the bucket.
cat >"$WORK/anonymous.json" <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {"AWS": ["*"]},
      "Action": ["s3:GetObject"],
      "Resource": ["arn:aws:s3:::${BUCKET}/*"]
    }
  ]
}
EOF
rc anonymous set-json "$WORK/anonymous.json" "tlogroot/$BUCKET"

POLICY_NAME="${BUCKET}-rw"
echo "==> policy: $POLICY_NAME"
cat >"$WORK/policy.json" <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:ListBucket", "s3:GetBucketLocation"],
      "Resource": ["arn:aws:s3:::${BUCKET}"]
    },
    {
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": ["arn:aws:s3:::${BUCKET}/*"]
    }
  ]
}
EOF
rc admin policy create tlogroot "$POLICY_NAME" "$WORK/policy.json"

echo "==> user: $BUCKET_USER"
GENERATED=0
if [ -z "$BUCKET_PASSWORD" ]; then
  if rc admin user info tlogroot "$BUCKET_USER" >/dev/null 2>&1; then
    echo "    user exists: password unchanged"
  else
    BUCKET_PASSWORD="$(openssl rand -base64 48 | tr -d '/+=\n' | cut -c1-40)"
    GENERATED=1
  fi
fi
if [ -n "$BUCKET_PASSWORD" ]; then
  # rc takes this secret as an argument only, so `ps` can see it for a moment.
  rc admin user add tlogroot "$BUCKET_USER" "$BUCKET_PASSWORD"
fi
rc admin policy attach tlogroot "$POLICY_NAME" --user "$BUCKET_USER"

# Print the credentials before the check, so a failed check cannot lose a
# generated password.
echo
echo "Created. Put this in the uploader's environment (keep it secret):"
echo
echo "S3_ENDPOINT=$ENDPOINT"
echo "S3_ACCESS_KEY=$BUCKET_USER"
echo "S3_SECRET_KEY=${BUCKET_PASSWORD:-<unchanged>}"
echo "S3_BUCKET=$BUCKET"
[ "$GENERATED" = 1 ] && echo "# password was generated; it is not stored anywhere else"
echo
echo "Download URL: $ENDPOINT/$BUCKET/<filename>"

if [ -z "$BUCKET_PASSWORD" ]; then
  echo "Check skipped: the user's password was not given."
  exit 0
fi

echo
echo "==> check"
RC_HOST_tlogapp="$(rc_host "$BUCKET_USER" "$BUCKET_PASSWORD")"
export RC_HOST_tlogapp
PROBE="probe-$(openssl rand -hex 8).txt"
echo probe >"$WORK/$PROBE"
rc cp "$WORK/$PROBE" "tlogapp/$BUCKET/$PROBE" >/dev/null
GET="$(curl -s -m 20 -o /dev/null -w '%{http_code}' "$ENDPOINT/$BUCKET/$PROBE")"
LIST="$(curl -s -m 20 -o /dev/null -w '%{http_code}' "$ENDPOINT/$BUCKET?list-type=2")"
rc rm "tlogapp/$BUCKET/$PROBE" >/dev/null || echo "    could not delete $PROBE, remove it by hand" >&2
echo "    anonymous download: $GET (want 200)"
echo "    anonymous list:     $LIST (want 403)"
[ "$GET" = 200 ] && [ "$LIST" = 403 ] || { echo "Check FAILED." >&2; exit 1; }
echo "    ok"
