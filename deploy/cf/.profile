# SPDX-License-Identifier: Apache-2.0
# Writes KUBECONFIG from KUBECONFIG_B64. CF sources this file, so "exit" fails
# the start and shell options must stay in a subshell.

if [ -z "${KUBECONFIG:-}" ]; then
  echo "KUBECONFIG is not set: set it in the manifest, see deploy/cf/README.md" >&2
  exit 1
fi
if [ -z "${KUBECONFIG_B64:-}" ]; then
  echo "KUBECONFIG_B64 is not set: run 'cf set-env', see deploy/cf/README.md" >&2
  exit 1
fi
if ! (
  umask 077
  rm -f "$KUBECONFIG" &&
    printf '%s' "$KUBECONFIG_B64" | base64 -d >"$KUBECONFIG" 2>/dev/null
); then
  rm -f "$KUBECONFIG"
  echo "KUBECONFIG_B64 could not be decoded into KUBECONFIG: see deploy/cf/README.md" >&2
  exit 1
fi
