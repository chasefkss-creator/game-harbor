#!/bin/bash
set -eu
cd "$(dirname "$0")"
if [[ $EUID != 0 || $# != 1 ]]; then
 echo "Usage: sudo bash install-service.sh PUBLIC_IPV4"
 exit 1
fi
python3 -c 'import ipaddress, sys
address = ipaddress.IPv4Address(sys.argv[1])
if not address.is_global or address.is_multicast: sys.exit("Use your VPS public IPv4 address.")' "$1"
for f in /etc/game-harbor-community.conf /usr/local/bin/harbor-community /etc/systemd/system/game-harbor.service /var/lib/game-harbor; do
 if [[ -e $f ]]; then echo "Already present: $f. Exiting without replacing an existing service."; exit 1; fi
done
install -m 0755 harbor-community /usr/local/bin/harbor-community
install -m 0644 game-harbor.service /etc/systemd/system/game-harbor.service
printf 'PUBLIC_ENDPOINT=%s:18879\n' "$1" > /etc/game-harbor-community.conf
systemctl daemon-reload
systemctl enable --now game-harbor.service
for i in {1..20}; do
 if [[ -s /var/lib/game-harbor/join-code ]]; then
  echo "Ready. Run sudo cat /var/lib/game-harbor/join-code in a private terminal to retrieve your community code."
  exit 0
 fi
 sleep 0.5
done
echo "Check systemctl status game-harbor.service"
exit 1
