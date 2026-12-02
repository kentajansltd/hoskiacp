#!/usr/bin/env bash
# HoskiaCP installer for a fresh Ubuntu 24.04 server.
#
# Run from an unpacked release (or the repo after "make build"):
#   sudo ./packaging/install.sh
#
# Safe to re-run: existing config, database and certificates are kept.
set -euo pipefail

SRC_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${SRC_DIR}/bin"
PHP_VERSION="8.3"

say()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
fail() { printf '\033[1;31mHata:\033[0m %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || fail "root olarak çalıştırın (sudo)."
. /etc/os-release
[[ "${ID}" == "ubuntu" && "${VERSION_ID}" == "24.04" ]] || fail "yalnız Ubuntu 24.04 destekleniyor (bulunan: ${PRETTY_NAME})."
for b in hoskia hoskia-agent hoskia-web; do
  [[ -x "${BIN_DIR}/${b}" ]] || fail "${BIN_DIR}/${b} yok; önce 'make build' çalıştırın."
done

say "Paketler kuruluyor (nginx, php${PHP_VERSION}-fpm, acl, openssl)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y -q nginx "php${PHP_VERSION}-fpm" "php${PHP_VERSION}-cli" acl openssl

say "Sistem kullanıcı ve grupları"
getent group hoskia >/dev/null || groupadd --system hoskia
id -u hoskia >/dev/null 2>&1 || useradd --system --gid hoskia --home-dir /var/lib/hoskia/web --no-create-home --shell /usr/sbin/nologin hoskia
getent group hoskia-users >/dev/null || groupadd --system hoskia-users

say "Dizinler"
install -d -m 0755 -o root -g root /opt/hoskia /opt/hoskia/bin /etc/hoskia /etc/hoskia/templates
install -d -m 0700 -o root -g root /etc/hoskia/ssl /etc/hoskia/panel-ssl
install -d -m 0711 -o root -g root /var/lib/hoskia
install -d -m 0700 -o hoskia -g hoskia /var/lib/hoskia/web
install -d -m 0700 -o root -g root /var/lib/hoskia/acme
install -d -m 0755 -o root -g root /var/lib/hoskia/acme-webroot
install -d -m 0750 -o root -g adm /var/log/hoskia
install -d -m 0755 -o root -g root /etc/nginx/hoskia /etc/nginx/hoskia/sites /var/log/nginx/hoskia

say "İkili dosyalar /opt/hoskia/bin altına"
for b in hoskia hoskia-agent hoskia-web; do
  install -m 0755 -o root -g root "${BIN_DIR}/${b}" "/opt/hoskia/bin/${b}"
done
ln -sf /opt/hoskia/bin/hoskia /usr/local/sbin/hoskia

if [[ ! -f /etc/hoskia/hoskia.toml ]]; then
  install -m 0644 -o root -g root "${SRC_DIR}/packaging/hoskia.toml" /etc/hoskia/hoskia.toml
fi

say "Panel TLS sertifikası"
if [[ ! -f /etc/hoskia/panel-ssl/fullchain.pem ]]; then
  # Self-signed until a Let's Encrypt certificate for the panel host is
  # issued (Phase 4).
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 825 \
    -subj "/CN=$(hostname -f 2>/dev/null || hostname)" \
    -keyout /etc/hoskia/panel-ssl/privkey.pem -out /etc/hoskia/panel-ssl/fullchain.pem 2>/dev/null
  chmod 600 /etc/hoskia/panel-ssl/privkey.pem
  chmod 644 /etc/hoskia/panel-ssl/fullchain.pem
fi

say "nginx"
install -m 0644 "${SRC_DIR}/packaging/nginx/panel.conf" /etc/nginx/hoskia/panel.conf
install -m 0644 "${SRC_DIR}/packaging/nginx/hoskia.conf" /etc/nginx/conf.d/hoskia.conf
# Ubuntu's default site also claims default_server on port 80.
rm -f /etc/nginx/sites-enabled/default
install -m 0644 "${SRC_DIR}/packaging/logrotate/hoskia-nginx" /etc/logrotate.d/hoskia-nginx
nginx -t
systemctl enable --now nginx
systemctl reload nginx

say "PHP-FPM"
systemctl enable --now "php${PHP_VERSION}-fpm"

say "systemd servisleri"
install -m 0644 "${SRC_DIR}/packaging/systemd/hoskia-agent.service" /etc/systemd/system/hoskia-agent.service
install -m 0644 "${SRC_DIR}/packaging/systemd/hoskia-web.service" /etc/systemd/system/hoskia-web.service
systemctl daemon-reload
systemctl enable hoskia-agent hoskia-web
systemctl restart hoskia-agent
for i in $(seq 1 20); do [[ -S /run/hoskia/agent.sock ]] && break; sleep 0.25; done
systemctl restart hoskia-web

if ! /opt/hoskia/bin/hoskia --json user list 2>/dev/null | grep -q '"role": "admin"'; then
  say "İlk yöneticiyi oluşturun"
  read -r -p "Yönetici e-postası: " ADMIN_EMAIL
  /opt/hoskia/bin/hoskia admin create --name admin --email "${ADMIN_EMAIL}"
fi

IP="$(hostname -I | awk '{print $1}')"
say "Kurulum tamam. Panel: https://${IP}:8443  (kullanıcı: admin)"
echo "    Sertifika şimdilik kendinden imzalı; tarayıcı uyarısı beklenir."
