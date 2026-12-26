#!/bin/sh
# Runs when the Nginx container starts (/docker-entrypoint.d). Behind a TLS proxy on the
# Docker host every connection arrives from the gateway of the container's network, so
# the API's per-address sign-in limit would count all visitors as one. This trusts the
# gateway, and only it, to name the client in the last X-Forwarded-For entry; earlier
# entries come from the client itself and are ignored. REAL_IP_FROM adds the addresses or
# networks of other proxies (separated by spaces), such as one in another container.
set -eu

target=/etc/nginx/conf.d/real-ip.conf
gateway="$(ip route | awk '$1 == "default" { print $3; exit }')"
{
  for source in $gateway ${REAL_IP_FROM:-}; do
    printf 'set_real_ip_from %s;\n' "$source"
  done
  printf 'real_ip_header X-Forwarded-For;\nreal_ip_recursive off;\n'
} > "$target"
