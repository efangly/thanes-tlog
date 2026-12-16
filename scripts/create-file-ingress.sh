#!/usr/bin/env bash
# Publish the external RustFS (http://siamatic.co.th:9000) as https://file.siamatic.work
# through the cluster's nginx ingress, with a Let's Encrypt certificate. Safe to re-run.
#
#   ./scripts/create-file-ingress.sh            # show, ask, apply, check
#   ./scripts/create-file-ingress.sh --dry-run  # validate against the cluster only
#
# Settings (environment): HOST, NAMESPACE, PATH_PREFIX, ISSUER, BACKEND_HOST,
# BACKEND_PORT, MAX_BODY. PATH_PREFIX=/tlog-firmware exposes that bucket only.
set -euo pipefail

HOST="${HOST:-file.siamatic.work}"
NAMESPACE="${NAMESPACE:-smtrack}"
PATH_PREFIX="${PATH_PREFIX:-/}"
ISSUER="${ISSUER:-thanes-auth-issuer}" # ClusterIssuer, owned by thanes-auth
BACKEND_HOST="${BACKEND_HOST:-siamatic.co.th}"
BACKEND_PORT="${BACKEND_PORT:-9000}"
MAX_BODY="${MAX_BODY:-20m}" # largest upload
NAME=file-siamatic-work

command -v kubectl >/dev/null 2>&1 || { echo "kubectl not found" >&2; exit 1; }
CONTEXT="$(kubectl config current-context)"

manifest() {
  cat <<EOF
apiVersion: v1
kind: Service
metadata:
  name: ${NAME}-rustfs
  namespace: ${NAMESPACE}
spec:
  type: ExternalName
  externalName: ${BACKEND_HOST}
  ports:
    - name: http
      port: ${BACKEND_PORT}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: ${NAME}
  namespace: ${NAMESPACE}
  annotations:
    cert-manager.io/cluster-issuer: ${ISSUER}
    nginx.ingress.kubernetes.io/proxy-body-size: "${MAX_BODY}"
spec:
  ingressClassName: nginx
  tls:
    - hosts:
        - ${HOST}
      secretName: ${NAME}-tls
  rules:
    - host: ${HOST}
      http:
        paths:
          - path: ${PATH_PREFIX}
            pathType: Prefix
            backend:
              service:
                name: ${NAME}-rustfs
                port:
                  number: ${BACKEND_PORT}
EOF
}

echo "Cluster: $CONTEXT"
manifest
echo
manifest | kubectl apply --dry-run=server -f -
[ "${1:-}" = "--dry-run" ] && exit 0

read -r -p "Apply to $CONTEXT? [y/N] " answer
[ "$answer" = y ] || { echo "Stopped, nothing changed."; exit 1; }
manifest | kubectl apply -f -

echo "==> waiting for the certificate"
kubectl -n "$NAMESPACE" wait --for=create "certificate/${NAME}-tls" --timeout=60s
kubectl -n "$NAMESPACE" wait --for=condition=Ready "certificate/${NAME}-tls" --timeout=300s

# Any answer from RustFS will do; --fail is left out on purpose (403 is expected).
code="$(curl -sS -m 20 -o /dev/null -w '%{http_code}' "https://${HOST}${PATH_PREFIX%/}/")"
echo "https://${HOST}${PATH_PREFIX%/}/ -> HTTP $code (403 = RustFS is answering)"
[ "$code" = 403 ] || { echo "Unexpected answer, check the ingress." >&2; exit 1; }
