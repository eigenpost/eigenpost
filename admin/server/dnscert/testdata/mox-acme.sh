#!/bin/sh
# The certificate test's mox (backend/compose.test.yaml): a mail server for
# example.test at mail.example.test with its own certificates from the test CA
# (Pebble) over ACME, as installed, so certificates handed in by DNS proof can
# be told from its own. A new server every start; administrator password
# moxadmin, its admin interface over plain HTTP on 1080 for the tests.
set -eu

CONF=/mox/config
T=$(printf '\t')
mkdir -p "$CONF" /mox/data

cat >"$CONF/mox.conf" <<CONF
DataDir: ../data
User: 1000
LogLevel: info
Hostname: mail.example.test
AdminPasswordFile: adminpasswd
TLS:
${T}CA:
${T}${T}AdditionalToSystem: true
${T}${T}CertFiles:
${T}${T}${T}- /pebble-ca/pebble.minica.pem
ACME:
${T}pebble:
${T}${T}DirectoryURL: https://pebble:14000/dir
${T}${T}ContactEmail: postmaster@example.test
Listeners:
${T}public:
${T}${T}IPs:
${T}${T}${T}- 0.0.0.0
${T}${T}TLS:
${T}${T}${T}ACME: pebble
${T}${T}SMTP:
${T}${T}${T}Enabled: true
${T}${T}AccountHTTPS:
${T}${T}${T}Enabled: true
${T}${T}AdminHTTP:
${T}${T}${T}Enabled: true
${T}${T}${T}Port: 1080
Postmaster:
${T}Account: postmaster
${T}Mailbox: Postmaster
CONF

cat >"$CONF/domains.conf" <<CONF
Domains:
${T}example.test:
${T}${T}LocalpartCatchallSeparator: +
Accounts:
${T}postmaster:
${T}${T}Domain: example.test
${T}${T}Destinations:
${T}${T}${T}postmaster@example.test: nil
CONF

# Its name in the test DNS before it starts, as on a real server: mox asks the
# CA for its own certificate at start, once, and the CA checks it at this
# address. So the CA is up first.
IP=$(ip -4 -o addr show | awk '{ sub(/\/.*/, "", $4); print $4 }' | grep -v '^127\.' | head -n 1)
until wget -q -O /dev/null --no-check-certificate https://pebble:14000/dir; do sleep 1; done
wget -q -O /dev/null --post-data "{\"host\":\"mail.example.test.\",\"addresses\":[\"$IP\"]}" http://challtestsrv:8055/add-a

printf 'moxadmin' | mox -config "$CONF/mox.conf" setadminpassword
chown -R 1000 /mox
exec mox -config "$CONF/mox.conf" serve
