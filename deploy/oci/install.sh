#!/usr/bin/env bash
set -euo pipefail

# One-command DEMO installer for Oracle Cloud Infrastructure (OCI) Always Free
# Target: Ubuntu 22.04 / 24.04 on VM.Standard.A1.Flex (linux/arm64) or x86_64
# Stack:  PostgreSQL 17 + Go API/SPA (APP_MODE=web, LLM_PROVIDER=disabled, local encrypted vault) + Caddy HTTPS

REPO_URL="${REPO_URL:-https://github.com/risingrishabh/ca-compliance-app.git}"
REPO_BRANCH="${REPO_BRANCH:-main}"
INSTALL_DIR="${INSTALL_DIR:-/opt/ca-compliance-app}"
ENV_FILE="${INSTALL_DIR}/.env.oci"
COMPOSE_FILE="deploy/oci/docker-compose.oci.yml"

if [[ "$(id -u)" -ne 0 ]]; then
  echo "Please run as root (e.g. curl -fsSL ... | sudo bash)." >&2
  exit 1
fi

ARCH="$(dpkg --print-architecture 2>/dev/null || uname -m)"
echo "==> Detected host architecture: ${ARCH}"

export DEBIAN_FRONTEND=noninteractive

echo "==> [1/6] Installing system prerequisites & Docker Engine (${ARCH})..."
apt-get update -qq
apt-get install -y -qq ca-certificates curl git gnupg openssl lsb-release iptables-persistent >/dev/null

if ! command -v docker >/dev/null 2>&1; then
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor --yes -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
  UBUNTU_CODENAME="$(. /etc/os-release && echo "${VERSION_CODENAME}")"
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu ${UBUNTU_CODENAME} stable" \
    > /etc/apt/sources.list.d/docker.list
  apt-get update -qq
  apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin >/dev/null
  systemctl enable --now docker
fi

echo "==> [2/6] Opening TCP ports 80 and 443 in OCI Ubuntu iptables..."
open_iptables_port() {
  local port="$1"
  if iptables -C INPUT -p tcp --dport "${port}" -j ACCEPT 2>/dev/null; then
    return 0
  fi
  # OCI Ubuntu images include a REJECT rule in INPUT; insert ACCEPT immediately before it.
  local reject_line
  reject_line="$(iptables -L INPUT --line-numbers -n | awk '/REJECT/{print $1; exit}')"
  if [[ -n "${reject_line}" ]]; then
    iptables -I INPUT "${reject_line}" -m state --state NEW -p tcp --dport "${port}" -j ACCEPT
  else
    iptables -I INPUT 1 -m state --state NEW -p tcp --dport "${port}" -j ACCEPT
  fi
}

open_iptables_port 80
open_iptables_port 443
mkdir -p /etc/iptables
iptables-save > /etc/iptables/rules.v4
if command -v netfilter-persistent >/dev/null 2>&1; then
  netfilter-persistent save >/dev/null 2>&1 || true
fi
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -qi "Status: active"; then
  ufw allow 80/tcp >/dev/null || true
  ufw allow 443/tcp >/dev/null || true
fi

echo "==> [3/6] Detecting public IPv4 address for HTTPS (sslip.io)..."
PUBLIC_IP="${PUBLIC_IP:-}"
if [[ -z "${PUBLIC_IP}" ]]; then
  PUBLIC_IP="$(curl -4 -fsS --max-time 6 https://api.ipify.org 2>/dev/null || curl -4 -fsS --max-time 6 https://ifconfig.me/ip 2>/dev/null || true)"
fi
if [[ -z "${PUBLIC_IP}" ]]; then
  echo "ERROR: Could not detect public IPv4 address. Re-run with PUBLIC_IP=<your-vm-public-ip>." >&2
  exit 1
fi
DEMO_DOMAIN="${DEMO_DOMAIN:-${PUBLIC_IP}.sslip.io}"
echo "    Public IP:   ${PUBLIC_IP}"
echo "    Demo Domain: https://${DEMO_DOMAIN}"

echo "==> [4/6] Fetching repository into ${INSTALL_DIR}..."
if [[ -d "${INSTALL_DIR}/.git" ]]; then
  git -C "${INSTALL_DIR}" fetch --depth 1 origin "${REPO_BRANCH}"
  git -C "${INSTALL_DIR}" checkout -B "${REPO_BRANCH}" "origin/${REPO_BRANCH}"
else
  git clone --depth 1 --branch "${REPO_BRANCH}" "${REPO_URL}" "${INSTALL_DIR}"
fi

if [[ ! -f "${ENV_FILE}" ]]; then
  echo "==> Generating fresh demo credentials & AES-256 storage key in ${ENV_FILE}..."
  POSTGRES_PASSWORD="$(openssl rand -hex 16)"
  STORAGE_ENC_KEY_B64="$(openssl rand -base64 32 | tr -d '\n')"
  DEMO_CA_EMAIL="${DEMO_CA_EMAIL:-ca@demo.cacompliance.in}"
  DEMO_CA_PASSWORD="CA-$(openssl rand -base64 12 | tr -dc 'A-Za-z0-9' | head -c 12)!"
  DEMO_TRAINEE_EMAIL="${DEMO_TRAINEE_EMAIL:-trainee@demo.cacompliance.in}"
  DEMO_TRAINEE_PASSWORD="TR-$(openssl rand -base64 12 | tr -dc 'A-Za-z0-9' | head -c 12)!"

  cat > "${ENV_FILE}" <<EOF
DEMO_DOMAIN=${DEMO_DOMAIN}
POSTGRES_DB=ca_compliance
POSTGRES_USER=ca_app
POSTGRES_PASSWORD=${POSTGRES_PASSWORD}
STORAGE_ENC_KEY_B64=${STORAGE_ENC_KEY_B64}
DEMO_CA_EMAIL=${DEMO_CA_EMAIL}
DEMO_CA_PASSWORD=${DEMO_CA_PASSWORD}
DEMO_TRAINEE_EMAIL=${DEMO_TRAINEE_EMAIL}
DEMO_TRAINEE_PASSWORD=${DEMO_TRAINEE_PASSWORD}
EOF
  chmod 600 "${ENV_FILE}"
else
  echo "==> Reusing existing secrets from ${ENV_FILE} (updating DEMO_DOMAIN=${DEMO_DOMAIN})..."
  sed -i "s|^DEMO_DOMAIN=.*|DEMO_DOMAIN=${DEMO_DOMAIN}|" "${ENV_FILE}"
fi

# shellcheck disable=SC1090
source "${ENV_FILE}"

echo "==> [5/6] Building ARM64/multi-arch containers & starting stack (PostgreSQL 17 + Go Server + Caddy)..."
cd "${INSTALL_DIR}"
docker compose -f "${COMPOSE_FILE}" --env-file "${ENV_FILE}" up -d --build

echo "==> Waiting for Go API server healthcheck..."
for i in $(seq 1 45); do
  if docker compose -f "${COMPOSE_FILE}" --env-file "${ENV_FILE}" exec -T server wget -qO- http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    break
  fi
  sleep 2
done

echo "==> [6/6] Seeding synthetic demo companies + 1 CA login + 1 Trainee login..."
docker compose -f "${COMPOSE_FILE}" --env-file "${ENV_FILE}" exec -T server /app/seed-demo

echo "==> Checking HTTPS endpoint (Caddy automatic Let's Encrypt certificate)..."
HTTPS_OK=0
for i in $(seq 1 15); do
  if curl -fsS --max-time 5 "https://${DEMO_DOMAIN}/healthz" >/dev/null 2>&1; then
    HTTPS_OK=1
    break
  fi
  sleep 2
done

echo ""
echo "========================================================================"
echo "  CA Compliance & Reconciliation App — OCI Always Free DEMO Ready!"
echo "========================================================================"
echo "  Web App URL:       https://${DEMO_DOMAIN}"
if [[ "${HTTPS_OK}" -eq 1 ]]; then
  echo "  HTTPS Status:      VERIFIED (Let's Encrypt TLS active)"
else
  echo "  HTTPS Status:      Pending — ensure OCI VCN Security List allows"
  echo "                     Ingress TCP 80 & 443 from 0.0.0.0/0, then open:"
  echo "                     https://${DEMO_DOMAIN}"
fi
echo ""
echo "  Demo Mode:         APP_MODE=web | LLM_PROVIDER=disabled (tasks queued)"
echo "  Demo Data:         3 synthetic companies (zero real client data)"
echo ""
echo "  Partner CA Login:  ${DEMO_CA_EMAIL}"
echo "  Partner CA Pass:   ${DEMO_CA_PASSWORD}"
echo ""
echo "  Trainee Login:     ${DEMO_TRAINEE_EMAIL}"
echo "  Trainee Pass:      ${DEMO_TRAINEE_PASSWORD}"
echo ""
echo "  Secrets saved at:  ${ENV_FILE} (chmod 600)"
echo "  View logs:         cd ${INSTALL_DIR} && sudo docker compose -f ${COMPOSE_FILE} --env-file ${ENV_FILE} logs -f"
echo "  Stop stack:        cd ${INSTALL_DIR} && sudo docker compose -f ${COMPOSE_FILE} --env-file ${ENV_FILE} down"
echo "  Wipe stack+data:   cd ${INSTALL_DIR} && sudo docker compose -f ${COMPOSE_FILE} --env-file ${ENV_FILE} down -v"
echo "========================================================================"
