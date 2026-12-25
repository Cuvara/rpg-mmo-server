#!/usr/bin/env bash
# Rebuild the host-side deployment contract on a fresh Ubuntu 24.04 VM.
#
# The default is a complete, side-effect-free dry run. Use --apply only during
# an operator-maintained maintenance window. Secret values are read from the
# process environment or a private file and are never printed by this script.
set +x
set -euo pipefail
umask 077

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd -- "$SCRIPT_DIR/../../../.." && pwd)
APPLY=0
FORCE=0
PHASES=()
ENV_FILES=()
RENDER_FILES=()
CONTAINER=0
TEMP_DIR=''
cleanup() { [[ -z $TEMP_DIR ]] || rm -rf -- "$TEMP_DIR"; }
trap cleanup EXIT

usage() {
  cat <<'USAGE'
Usage: bootstrap.sh [--dry-run|--apply] [--force] [--container] [--phase NAME]...
                    [--env-file DEST=PRIVATE_FILE] [--render-env TEMPLATE=DEST]

Phases: packages docker sysctl users sudoers files tenant-backup checkout env systemd tls runner platform
The default is --dry-run and all phases. --apply is required for changes.
--container skips Docker Engine, swap/sysctl activation, systemd and runners.
Runtime-only inputs include RPG_DEPLOY_KEY_FILE, RPG_HOST_NAME,
GITHUB_RUNNER_TOKEN, and environment values referenced by templates/*.example.
USAGE
}

die() { printf 'bootstrap: error: %s\n' "$*" >&2; exit 1; }
note() { printf 'bootstrap: %s\n' "$*"; }

phase_selected() {
  local wanted=$1 phase
  ((${#PHASES[@]} == 0)) && return 0
  for phase in "${PHASES[@]}"; do
    [[ $phase == all || $phase == "$wanted" ]] && return 0
  done
  return 1
}

action() {
  if ((APPLY)); then
    "$@"
  else
    printf '[dry-run]'
    printf ' %q' "$@"
    printf '\n'
  fi
}

action_secret() {
  if ((APPLY)); then
    # Runner config logs are private to the runner; never mirror its output here.
    "$@" >/dev/null 2>&1 || die 'runner configuration failed; inspect its private _diag directory'
  else
    printf '[dry-run] configure runner (registration token omitted)\n'
  fi
}

write_file() {
  local path=$1 mode=$2 owner=$3 group=$4 content=$5
  if ((APPLY)); then
    mkdir -p -- "$(dirname -- "$path")"
    local tmp
    tmp=$(mktemp)
    printf '%s\n' "$content" >"$tmp"
    install -m "$mode" -o "$owner" -g "$group" "$tmp" "$path"
    rm -f -- "$tmp"
  else
    printf '[dry-run] write %s (mode %s, owner %s:%s)\n' "$path" "$mode" "$owner" "$group"
  fi
}

copy_file() {
  local source=$1 dest=$2 mode=${3:-0755} owner=${4:-root} group=${5:-root}
  [[ -f $source ]] || die "source file is missing: $source"
  if ((APPLY)); then
    install -D -m "$mode" -o "$owner" -g "$group" "$source" "$dest"
  else
    printf '[dry-run] install -D -m %s -o %s -g %s %s %s\n' "$mode" "$owner" "$group" "$source" "$dest"
  fi
}

ensure_dir() {
  local path=$1 mode=${2:-0755} owner=${3:-root} group=${4:-root}
  if ((APPLY)); then
    install -d -m "$mode" -o "$owner" -g "$group" "$path"
  else
    printf '[dry-run] install -d -m %s -o %s -g %s %s\n' "$mode" "$owner" "$group" "$path"
  fi
}

ensure_root() {
  ((APPLY)) || return 0
  [[ $(id -u) == 0 ]] || die '--apply must run as root (use sudo)'
}

temp_dir() {
  if [[ -z $TEMP_DIR ]]; then TEMP_DIR=$(mktemp -d); fi
}

skip_container() {
  if ((CONTAINER)); then note "SKIP: $* (container rehearsal)"; return 0; fi
  return 1
}

phase_packages() {
  note 'phase packages'
  ensure_root
  action apt-get update
  action env DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl git openssh-client \
    openssl jq unzip uidmap xvfb sudo python3 iptables iproute2 procps netcat-openbsd \
    tar gzip xz-utils util-linux unattended-upgrades ec2-instance-connect \
    fonts-freefont-ttf fonts-ipafont-gothic fonts-liberation fonts-noto-color-emoji \
    fonts-tlwg-loma-otf fonts-unifont fonts-wqy-zenhei libasound2t64 \
    libatk-bridge2.0-0t64 libatk1.0-0t64 libatspi2.0-0t64 libcairo2 libcups2t64 \
    libdbus-1-3 libdrm2 libfontconfig1 libfreetype6 libgbm1 libglib2.0-0t64 \
    libnspr4 libnss3 libpango-1.0-0 libx11-6 libxcb1 libxcomposite1 libxdamage1 \
    libxext6 libxfixes3 libxkbcommon0 libxrandr2 xfonts-cyrillic xfonts-scalable
  local arch go_arch age_arch aws_arch go_version age_version
  go_version=${RPG_GO_VERSION:-1.26.0}
  age_version=${RPG_AGE_VERSION:-1.4.0}
  [[ $go_version =~ ^1\.26\.[0-9]+$ ]] || die 'Go must stay on the 1.26 line'
  [[ $age_version =~ ^1\.([3-9]|[1-9][0-9]+)\.[0-9]+$ ]] || die 'age must be a release >= 1.3'
  # Pinned sha256 of the upstream release tarballs for the default version (from the
  # GitHub release asset digests). Another version needs RPG_AGE_SHA256 for this arch.
  local age_digest=${RPG_AGE_SHA256:-}
  if [[ -z $age_digest && $age_version == 1.4.0 ]]; then
    case $(uname -m) in
      aarch64|arm64) age_digest=2d6f8a8c3eb30f365103993601a71fce71e57eeccf6a4c43c42192f899eab436 ;;
      *) age_digest=63d2f666efd5456eff86c956449ecb322f2b6eb6c5a5af4714ebb318650867cd ;;
    esac
  fi
  if ((APPLY)); then
    [[ $age_digest =~ ^[0-9a-f]{64}$ ]] || die "no pinned sha256 for age $age_version; set RPG_AGE_SHA256 to the release tarball digest"
  fi
  if ((APPLY)); then
    case $(uname -m) in
      x86_64) arch=amd64; go_arch=amd64; age_arch=amd64; aws_arch=x86_64 ;;
      aarch64|arm64) arch=arm64; go_arch=arm64; age_arch=arm64; aws_arch=aarch64 ;;
      *) die "unsupported architecture: $(uname -m)" ;;
    esac
  else
    arch=amd64; go_arch=amd64; age_arch=amd64; aws_arch=x86_64
  fi
  note "Go $go_version, age >= 1.3 ($age_version), and AWS CLI v2 will be installed for $arch"
  if ((APPLY)); then
    temp_dir
    if [[ ! -x /usr/local/go/bin/go ]] || [[ $(/usr/local/go/bin/go version) != *"go${go_version} "* ]]; then
      curl -fsSL "https://go.dev/dl/go${go_version}.linux-${go_arch}.tar.gz" -o "$TEMP_DIR/go.tgz"
      local go_digest
      curl -fsSL 'https://go.dev/dl/?mode=json&include=all' -o "$TEMP_DIR/go-releases.json"
      go_digest=$(jq -er --arg filename "go${go_version}.linux-${go_arch}.tar.gz" '.[] | .files[] | select(.filename == $filename) | .sha256' "$TEMP_DIR/go-releases.json")
      [[ $go_digest =~ ^[0-9a-f]{64}$ ]] || die 'Go release digest is unavailable'
      printf '%s  %s\n' "$go_digest" "$TEMP_DIR/go.tgz" | sha256sum -c - >/dev/null
      tar -C "$TEMP_DIR" -xzf "$TEMP_DIR/go.tgz"
      rm -rf /usr/local/go
      mv "$TEMP_DIR/go" /usr/local/go
    fi
    ln -sfn /usr/local/go/bin/go /usr/local/bin/go
    ln -sfn /usr/local/go/bin/gofmt /usr/local/bin/gofmt
    if [[ ! -x /usr/local/bin/age ]] || [[ $(/usr/local/bin/age --version) != "v${age_version}" ]]; then
      curl -fsSL "https://github.com/FiloSottile/age/releases/download/v${age_version}/age-v${age_version}-linux-${age_arch}.tar.gz" -o "$TEMP_DIR/age.tgz"
      printf '%s  %s\n' "$age_digest" "$TEMP_DIR/age.tgz" | sha256sum -c - >/dev/null
      tar -C "$TEMP_DIR" -xzf "$TEMP_DIR/age.tgz"
      install -m 0755 "$TEMP_DIR/age/age" "$TEMP_DIR/age/age-keygen" /usr/local/bin/
    fi
    if ! /usr/local/bin/aws --version 2>/dev/null | grep -q '^aws-cli/2\.'; then
      curl -fsSL "https://awscli.amazonaws.com/awscli-exe-linux-${aws_arch}.zip" -o "$TEMP_DIR/awscliv2.zip"
      unzip -q "$TEMP_DIR/awscliv2.zip" -d "$TEMP_DIR"
      "$TEMP_DIR/aws/install" --update
    fi
  else
    note "[dry-run] download https://go.dev/dl/go${go_version}.linux-${go_arch}.tar.gz if version differs; install /usr/local/go and symlink go/gofmt"
    note "[dry-run] download https://github.com/FiloSottile/age/releases/download/v${age_version}/age-v${age_version}-linux-${age_arch}.tar.gz if version differs; install age and age-keygen"
    note "[dry-run] download https://awscli.amazonaws.com/awscli-exe-linux-${aws_arch}.zip if AWS CLI v2 is absent; install --update"
  fi
}

phase_docker() {
  note 'phase Docker apt repository and engine'
  skip_container 'Docker Engine/repository installation and daemon activation' && return 0
  ensure_dir /etc/apt/keyrings 0755 root root
  action curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
  action chmod a+r /etc/apt/keyrings/docker.asc
  local suite=noble arch=amd64
  if ((APPLY)); then
    # shellcheck disable=SC1091
    source /etc/os-release
    [[ $ID == ubuntu && $VERSION_ID == 24.04 ]] || die 'Docker setup requires Ubuntu 24.04'
    suite=${UBUNTU_CODENAME:-$VERSION_CODENAME}
    arch=$(dpkg --print-architecture)
    [[ ! -e /etc/apt/sources.list.d/docker.list ]] || die 'legacy docker.list exists; consolidate the Docker apt source first (OPERATOR-STEPS.md)'
  fi
  write_file /etc/apt/sources.list.d/docker.sources 0644 root root "$(printf 'Types: deb\nURIs: https://download.docker.com/linux/ubuntu\nSuites: %s\nArchitectures: %s\nComponents: stable\nSigned-By: /etc/apt/keyrings/docker.asc' "$suite" "$arch")"
  action apt-get update
  action env DEBIAN_FRONTEND=noninteractive apt-get install -y docker-ce docker-ce-cli containerd.io \
    docker-buildx-plugin docker-compose-plugin docker-ce-rootless-extras
  action systemctl enable --now docker.service
}

phase_sysctl() {
  note 'phase sysctl and swap'
  ensure_root
  skip_container 'swap creation and sysctl activation' && return 0
  if ((APPLY)); then
    if [[ ! -e /swapfile ]]; then
      fallocate -l 4G /swapfile
      chmod 600 /swapfile
      mkswap /swapfile >/dev/null
    fi
    grep -qE '^/swapfile[[:space:]]' /etc/fstab || printf '/swapfile none swap sw 0 0\n' >>/etc/fstab
    if [[ $(stat -c %s /swapfile) != 4294967296 ]]; then die '/swapfile exists but is not 4 GiB; operator must reconcile it'; fi
    chmod 0600 /swapfile
    swapon --show=NAME --noheadings | grep -qx /swapfile || swapon /swapfile
  else
    note '[dry-run] create /swapfile only when absent, chmod 600, add fstab entry, and swapon --all'
  fi
  write_file /etc/sysctl.d/90-kcp.conf 0644 root root $'net.core.rmem_max=8388608\nnet.core.wmem_max=8388608'
  action sysctl --system
  action timedatectl set-timezone Etc/UTC
}

ensure_user() {
  local name=$1 home=$2
  if ((APPLY)); then
    if ! id "$name" >/dev/null 2>&1; then
      useradd --create-home --home-dir "$home" --shell /bin/bash --gid "$name" "$name"
    fi
  else
    printf '[dry-run] ensure user %s with home %s\n' "$name" "$home"
  fi
}

phase_users() {
  note 'phase users and groups'
  ensure_root
  local group
  for group in ubuntu gha-runner ghrunner hp-deploy docker sudo adm cdrom dip lxd; do
    if ((APPLY)); then
      getent group "$group" >/dev/null || groupadd "$group"
    else
      printf '[dry-run] ensure group %s\n' "$group"
    fi
  done
  ensure_user ubuntu /home/ubuntu
  ensure_user gha-runner /home/gha-runner
  ensure_user ghrunner /home/ghrunner
  ensure_user hp-deploy /home/hp-deploy
  action usermod -g ubuntu -G adm,cdrom,sudo,dip,lxd,docker ubuntu
  action usermod -g gha-runner -G docker gha-runner
  # ghrunner intentionally has no docker group membership; its runner .env points
  # to the operator-provisioned rootless Docker socket.
  action usermod -g ghrunner -G '' ghrunner
  action usermod -g hp-deploy -G docker hp-deploy
  action chmod 0750 /home/gha-runner /home/ghrunner
}

install_sudoer() {
  local name=$1 rule=$2
  if ((APPLY)); then
    temp_dir
    printf '%s\n' "$rule" >"$TEMP_DIR/$name"
    chmod 0440 "$TEMP_DIR/$name"
    visudo -c -f "$TEMP_DIR/$name"
    copy_file "$TEMP_DIR/$name" "/etc/sudoers.d/$name" 0440 root root
  else
    note "[dry-run] validate $name with visudo -c -f before install root:root 0440 /etc/sudoers.d/$name"
  fi
}

phase_sudoers() {
  note 'phase sudoers'
  ensure_dir /etc/sudoers.d 0750 root root
  install_sudoer ghrunner-hold 'ghrunner ALL=(root) NOPASSWD: /usr/local/bin/rpg-hold-check'
  install_sudoer hp-deploy-tenant-tls 'hp-deploy ALL=(root) NOPASSWD: /usr/bin/chown 65532\:65532 *'
  install_sudoer rpg-meta-deploy 'gha-runner ALL=(ubuntu) NOPASSWD: /usr/local/sbin/rpg-meta-deploy *'
  action visudo -c
}

# --- host installer staging (tests extract this block) ---
# The installers are run with --root into a private staging tree, then their
# public files are copied into the real host. HOST_ROOT is empty in production;
# tests pass a fake root so the whole step runs without touching the machine.
stage_host_installers() {
  local staging=$1 host_root=${2:-}
  # The installer merges the docker log caps into an existing daemon.json, so
  # stage the host's current file first. Without it a rebuilt VM would receive a
  # caps-only file and lose its own settings.
  if [[ -f $host_root/etc/docker/daemon.json ]]; then
    mkdir -p -- "$staging/etc/docker"
    cp -- "$host_root/etc/docker/daemon.json" "$staging/etc/docker/daemon.json"
  fi
  bash "$REPO_ROOT/backend/deploy/host/install-disk-hygiene.sh" --root "$staging"
  bash "$REPO_ROOT/backend/deploy/host/install-burn-in-collect.sh" --root "$staging"
}

# Copy the staged public files into the host. Existing behaviour is kept for
# /etc/rpg-mmo (only when absent), /usr/local/sbin and /etc/systemd/system.
# The journald drop-in and daemon.json are copied only when their content
# differs, so a rerun restarts nothing.
install_staged_host_files() {
  local staging=$1 host_root=${2:-}
  local file relative dest journald_changed=0 daemon_changed=0
  while IFS= read -r file; do
    relative=${file#"$staging"}
    dest=$host_root$relative
    case $relative in
      /etc/rpg-mmo/*) [[ -e $dest ]] || copy_file "$file" "$dest" 0644 ;;
      /usr/local/sbin/*) copy_file "$file" "$dest" 0755 ;;
      /etc/systemd/system/*) copy_file "$file" "$dest" 0644 ;;
      /etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf)
        if ! cmp -s "$file" "$dest" 2>/dev/null; then
          journald_changed=1
          ensure_dir "$(dirname -- "$dest")" 0755 root root
          copy_file "$file" "$dest" 0644
        fi
        ;;
      /etc/docker/daemon.json)
        if ! cmp -s "$file" "$dest" 2>/dev/null; then
          # --root skips the installer's own dockerd --validate, so validate
          # the staged file here before it replaces the host's.
          if command -v dockerd >/dev/null 2>&1 && ! dockerd --validate --config-file "$file" >/dev/null 2>&1; then
            die "dockerd --validate rejected the staged daemon.json; $dest left untouched"
          fi
          daemon_changed=1
          ensure_dir "$(dirname -- "$dest")" 0755 root root
          copy_file "$file" "$dest" 0644
        fi
        ;;
    esac
  done < <(find "$staging" -type f | sort)
  if ((journald_changed)) && ! ((CONTAINER)); then
    systemctl restart systemd-journald
    note 'systemd-journald restarted: journal size cap applies'
  fi
  if ((daemon_changed)); then
    restart_docker_if_idle
  fi
}

# Docker reads log-driver/log-opts only at start, and live-restore is off on the
# VM, so a restart stops every container. The phase order puts `docker` before
# `files`, so on a fresh or rebuilt VM dockerd is already running with no
# containers yet: restart it then, so the caps hold from the first container on.
# When any container runs (a re-bootstrap of a live host, or a restored stack)
# never restart: print a note, the caps apply after the next planned restart.
restart_docker_if_idle() {
  if ((CONTAINER)) || ! command -v docker >/dev/null 2>&1 || ! systemctl is-active --quiet docker.service; then
    note 'docker not running here: log caps in /etc/docker/daemon.json apply when dockerd starts'
    return 0
  fi
  local running
  if ! running=$(docker ps -q 2>/dev/null); then
    note 'docker ps failed: dockerd not restarted; log caps apply after the next dockerd restart'
  elif [[ -n $running ]]; then
    note 'containers are running: dockerd not restarted; log caps apply to containers created after the next dockerd restart'
  else
    systemctl restart docker.service
    note 'no container running: dockerd restarted, log caps apply'
  fi
}
# --- end host installer staging ---

phase_files() {
  note 'phase host scripts, hooks, and control directories'
  ensure_root
  ensure_dir /usr/local/sbin 0755 root root
  ensure_dir /usr/local/bin 0755 root root
  ensure_dir /etc/rpg-mmo 0755 root root
  ensure_dir /var/lib/rpg-deploy-control 2750 gha-runner ubuntu
  ensure_dir /var/lib/ci-runner-gate 0755 root root
  ensure_dir /var/lib/rpg-burn-in 0750 root root
  ensure_dir /var/backups/rpg-mmo-meta 0700 ubuntu ubuntu
  ensure_dir /var/backups/rpg-mmo 0700 ubuntu ubuntu
  ensure_dir /opt/rpg-mmo-test-cloud 0755 gha-runner gha-runner
  local directory
  for directory in backups bin deploy logs run scripts; do
    ensure_dir "/opt/rpg-mmo-test-cloud/$directory" 0755 gha-runner gha-runner
  done
  copy_file "$SCRIPT_DIR/host/ci-runner-fence" /usr/local/sbin/ci-runner-fence
  copy_file "$SCRIPT_DIR/host/ci-runner-gate" /usr/local/sbin/ci-runner-gate
  copy_file "$SCRIPT_DIR/host/rpg-hold-check" /usr/local/bin/rpg-hold-check
  copy_file "$REPO_ROOT/backend/deploy/meta-deploy.sh" /usr/local/sbin/rpg-meta-deploy
  # Existing installers provide the canonical file set, with --root separating
  # file installation from service activation (also works in the container).
  # Stage their output because --root / is normalized to the real root by the
  # existing installers. Copy only their public files into the actual host.
  if ((APPLY)); then
    temp_dir
    stage_host_installers "$TEMP_DIR/host-install"
    install_staged_host_files "$TEMP_DIR/host-install"
  else
    note '[dry-run] run host/install-disk-hygiene.sh and host/install-burn-in-collect.sh --root <private-staging-directory>'
    note '[dry-run] install staged /usr/local/sbin/rpg-disk-hygiene and rpg-burn-in-collect (0755 root:root), their systemd unit pairs (0644), and absent env examples (0644); no service is started'
    note '[dry-run] install staged /etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf (0644) and a merged /etc/docker/daemon.json (0644, json-file log caps); restart systemd-journald when the drop-in changed, restart docker only when no container runs'
  fi
  ensure_dir /home/ghrunner/hooks 0750 ghrunner ghrunner
  write_file /home/ghrunner/hooks/job-started.sh 0755 ghrunner ghrunner $'#!/bin/bash\n# Wait while a timed measurement holds the VM (deploy hold), up to 3 hours.\nfor i in $(seq 1 360); do\n  sudo -n /usr/local/bin/rpg-hold-check || exit 0\n  [ "$i" = 1 ] && echo "deploy hold present; waiting for the measurement to finish"\n  sleep 30\ndone\necho "deploy hold still present after 3 h; failing the job"; exit 1'
  write_file /home/ghrunner/hooks/job-completed.sh 0755 ghrunner ghrunner $'#!/bin/bash\ndocker builder prune -f --keep-storage 2gb >/dev/null 2>&1 || true\ndocker image prune -f >/dev/null 2>&1 || true\nexit 0'
}

# Root-owned copy of the tenant backup code, relative to backend/deploy. Keep in
# sync with CLOSURE in host/rpg-tenant-backup.
TENANT_BACKUP_LIB=/usr/local/lib/rpg-tenant-backup
TENANT_BACKUP_CLOSURE=(
  tenant/backup-tenants.sh
  tenant/lib.sh
  tenant/secrets.sh
  db/backup.sh
  db/redis-backup.sh
  db/offsite-backup.sh
  monitoring/notify.sh
  .env.example
)

# The platform transport runs as hp-deploy, which owns /srv/hosting-tenants.
# sudo must never execute code hp-deploy can write, so the deploy account gets
# one sudoers rule for a root-owned wrapper that runs this root-owned copy.
# Touches only the copy, the wrapper and /etc/sudoers.d/rpg-tenant-backup, so
# it can run alone; a rerun overwrites all three (refresh after a merge).
phase_tenant_backup() {
  note 'phase root-owned tenant backup wrapper, code copy and sudoers rule'
  ensure_root
  local template="$SCRIPT_DIR/templates/sudoers-tenant-backup" relative directory
  [[ -f $template ]] || die "template is missing: $template"
  [[ -f $SCRIPT_DIR/host/rpg-tenant-backup ]] || die "source file is missing: $SCRIPT_DIR/host/rpg-tenant-backup"
  for relative in "${TENANT_BACKUP_CLOSURE[@]}"; do
    [[ -f $REPO_ROOT/backend/deploy/$relative ]] || die "source file is missing: $REPO_ROOT/backend/deploy/$relative"
  done
  ensure_dir "$TENANT_BACKUP_LIB" 0755 root root
  for directory in tenant db monitoring; do
    ensure_dir "$TENANT_BACKUP_LIB/$directory" 0755 root root
  done
  for relative in "${TENANT_BACKUP_CLOSURE[@]}"; do
    copy_file "$REPO_ROOT/backend/deploy/$relative" "$TENANT_BACKUP_LIB/$relative" 0644 root root
  done
  # Record which commit the copy came from, only when the operator names it.
  # A copy refreshed without a commit must not keep a stale record.
  if [[ -n ${RPG_TENANT_BACKUP_COMMIT:-} ]]; then
    [[ $RPG_TENANT_BACKUP_COMMIT =~ ^[0-9a-f]{40}$ ]] || die 'RPG_TENANT_BACKUP_COMMIT must be a 40-character lowercase hex commit id'
    write_file "$TENANT_BACKUP_LIB/COMMIT" 0644 root root "$RPG_TENANT_BACKUP_COMMIT"
  elif ((APPLY)); then
    rm -f -- "$TENANT_BACKUP_LIB/COMMIT"
  fi
  copy_file "$SCRIPT_DIR/host/rpg-tenant-backup" /usr/local/sbin/rpg-tenant-backup 0755 root root
  install_sudoer rpg-tenant-backup "$(<"$template")"
  action visudo -c
}

phase_checkout() {
  note 'phase rpg-mmo-server checkout'
  ensure_root
  local deploy_dir=${RPG_DEPLOY_DIR:-/home/ubuntu/rpg-mmo-server}
  local repo=${RPG_DEPLOY_REPO:-git@github.com:Cuvara/rpg-mmo-server.git}
  local ref=${RPG_DEPLOY_REF:-develop}
  local key=${RPG_DEPLOY_KEY_FILE:-}
  if [[ -d "$deploy_dir/.git" ]]; then
    note "checkout already exists at $deploy_dir; no reset or overwrite is performed"
    return 0
  fi
  if [[ -z $key ]]; then
    note 'OPERATOR INPUT REQUIRED: RPG_DEPLOY_KEY_FILE (private deploy key, never committed)'
    ((APPLY)) && die 'deploy key is required to clone'
    key=/run/secrets/rpg-deploy-key
  fi
  ensure_dir /home/ubuntu/.ssh 0700 ubuntu ubuntu
  if ((APPLY)); then
    copy_file "$key" /home/ubuntu/.ssh/github_deploy 0600 ubuntu ubuntu
  else
    action install -m 0600 -o ubuntu -g ubuntu "$key" /home/ubuntu/.ssh/github_deploy
  fi
  write_file /home/ubuntu/.ssh/config 0600 ubuntu ubuntu $'Host github.com\n  IdentityFile ~/.ssh/github_deploy\n  IdentitiesOnly yes'
  if ((APPLY)); then
    install -d -o ubuntu -g ubuntu "$deploy_dir"
    sudo -u ubuntu env GIT_SSH_COMMAND='ssh -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -i /home/ubuntu/.ssh/github_deploy' git clone --branch "$ref" "$repo" "$deploy_dir"
  else
    printf '[dry-run] git clone --branch %q %q %q (deploy key value is never printed)\n' "$ref" "$repo" "$deploy_dir"
  fi
}

env_owner() {
  ENV_MODE=0600 ENV_OWNER=root ENV_GROUP=root
  case $1 in
    # Offsite settings for the root tenant backup: root only (backup-tenants.sh
    # refuses any other owner or a mode other than 0600/0400).
    /etc/rpg-mmo/tenant-backup.env) ;;
    /etc/rpg-mmo/*) ENV_MODE=0640; ENV_GROUP=ubuntu ;;
    /etc/rpg-meta-deploy.conf) ENV_MODE=0644 ;;
    /home/ubuntu/studio-hub/.env|/home/ubuntu/rpg-mmo-server/backend/deploy/.env) ENV_OWNER=ubuntu; ENV_GROUP=ubuntu ;;
    /opt/rpg-mmo-test-cloud/deploy/.env) ENV_OWNER=gha-runner; ENV_GROUP=gha-runner ;;
  esac
}

protect_env() {
  [[ $1 == /* ]] || die 'environment destination must be an absolute path'
  [[ ! -L $1 ]] || die "refusing a symlink environment destination: $1"
  [[ $FORCE == 1 || ! -e $1 ]] || die "refusing to overwrite existing $1; use --force"
}

ensure_env_parent() {
  local parent
  parent=$(dirname -- "$1")
  if [[ ! -d $parent ]]; then
    ensure_dir "$parent" 0750 "$ENV_OWNER" "$ENV_GROUP"
  fi
}

render_template() {
  local template=$1 destination=$2
  [[ -f $template ]] || die "template is missing: $template"
  env_owner "$destination"
  if ((APPLY)); then
    protect_env "$destination"
    ensure_env_parent "$destination"
    temp_dir
    # No eval/source/envsubst of operator data. Select quoting for Compose
    # dotenv files versus Bash/systemd files; reject multiline values.
    python3 - "$template" "$TEMP_DIR/rendered.env" "$destination" <<'PY'
import os
import pathlib
import re
import sys

pattern = re.compile(r'\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}')
dotenv = sys.argv[3].endswith('/.env') or sys.argv[3].startswith('/etc/hosting-platform/')

def replace(match):
    name, default = match.groups()
    value = os.environ.get(name) or default
    if value is None:
        raise ValueError('runtime value required: ' + name)
    if any(c in value for c in '\r\n\x00'):
        raise ValueError('multiline runtime value refused: ' + name)
    return value

lines = []
try:
    for line in pathlib.Path(sys.argv[1]).read_text().splitlines():
        if not line.strip() or line.lstrip().startswith('#'):
            lines.append(line)
            continue
        key, value = line.split('=', 1)
        if not re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*', key):
            raise ValueError('invalid template key')
        value = pattern.sub(replace, value)
        if dotenv:
            # Compose single quotes prevent $ interpolation. A final backslash
            # would escape the closing quote; require an operator-authored file
            # for that uncommon case rather than silently changing its value.
            if value.endswith('\\'):
                raise ValueError('trailing backslash requires a private env file: ' + key)
            lines.append(key + "='" + value.replace("'", "\\'") + "'")
        else:
            for char in ('\\', '"', '$', '`'):
                value = value.replace(char, '\\' + char)
            lines.append(key + '="' + value + '"')
    pathlib.Path(sys.argv[2]).write_text('\n'.join(lines) + '\n')
except ValueError as error:
    sys.exit(str(error))
PY
    copy_file "$TEMP_DIR/rendered.env" "$destination" "$ENV_MODE" "$ENV_OWNER" "$ENV_GROUP"
    rm -f -- "$TEMP_DIR/rendered.env"
  else
    printf '[dry-run] render %s -> %s (%s %s:%s; values omitted; overwrite requires --force)\n' "$template" "$destination" "$ENV_MODE" "$ENV_OWNER" "$ENV_GROUP"
  fi
}

phase_env() {
  note 'phase operator-owned environment files'
  ensure_root
  if ((${#RENDER_FILES[@]} == 0 && ${#ENV_FILES[@]} == 0)); then
    RENDER_FILES=(
      'offsite.env.example=/etc/rpg-mmo/offsite.env'
      'burn-in.env.example=/etc/rpg-mmo/burn-in.env'
      'disk-hygiene.env.example=/etc/rpg-mmo/disk-hygiene.env'
      'rpg-meta-deploy.conf.example=/etc/rpg-meta-deploy.conf'
    )
  fi
  local spec template destination source
  for spec in "${RENDER_FILES[@]}"; do
    [[ $spec == *=* ]] || die "--render-env expects TEMPLATE=DEST: $spec"
    template=${spec%%=*}; destination=${spec#*=}
    [[ $template = /* ]] || template="$SCRIPT_DIR/templates/$template"
    render_template "$template" "$destination"
  done
  for spec in "${ENV_FILES[@]}"; do
    [[ $spec == *=* ]] || die "--env-file expects DEST=PRIVATE_FILE: $spec"
    destination=${spec%%=*}; source=${spec#*=}
    [[ $destination = /* ]] || destination="/etc/rpg-mmo/$destination"
    [[ -f $source ]] || die "private env file is missing: $source"
    if ((APPLY)); then protect_env "$destination"; fi
    env_owner "$destination"
    if ((APPLY)); then ensure_env_parent "$destination"; fi
    copy_file "$source" "$destination" "$ENV_MODE" "$ENV_OWNER" "$ENV_GROUP"
  done
}

phase_systemd() {
  note 'phase systemd units and timers'
  ensure_root
  local unit
  for unit in "$REPO_ROOT"/backend/deploy/systemd/*.service "$REPO_ROOT"/backend/deploy/systemd/*.timer; do
    [[ -f $unit ]] || continue
    copy_file "$unit" "/etc/systemd/system/$(basename -- "$unit")" 0644 root root
  done
  local deploy_dir=${RPG_DEPLOY_DIR:-/home/ubuntu/rpg-mmo-server}/backend/deploy
  for unit in rpg-tenant-retired-prune rpg-tenant-backup rpg-notify-failure@; do
    write_file "/etc/systemd/system/$unit.service.d/deploy-dir.conf" 0644 root root "$(printf '[Service]\nEnvironment=RPG_DEPLOY_DIR=%s' "$deploy_dir")"
  done
  skip_container 'systemd daemon-reload, timer enable/start, Docker daemon and runner services' && return 0
  if ((APPLY)); then
    # The offsite pair intentionally matches the captured VM's fixed paths.
    [[ $deploy_dir == /home/ubuntu/rpg-mmo-server/backend/deploy ]] || die 'offsite units require the captured checkout path; adapt their drop-in before a custom path is used'
    [[ -r /etc/rpg-mmo/offsite.env && -s /etc/rpg-mmo/offsite-recipients.txt ]] || die 'offsite.env and the public recipients file are required before enabling timers'
    systemctl daemon-reload
    systemctl enable rpg-offsite-backup.timer rpg-tenant-retired-prune.timer \
      rpg-disk-hygiene.timer rpg-burn-in-collect.timer ci-runner-fence.timer ci-runner-gate.timer
    if [[ -r /etc/rpg-mmo/tenant-backup.env ]]; then
      systemctl enable rpg-tenant-backup.timer
    else
      note 'SKIP: tenant backup timer enable (absent on captured VM; supply tenant-backup.env before opting in)'
    fi
  else
    note '[dry-run] systemctl daemon-reload; enable offsite backup, retired prune, disk hygiene, burn-in, fence and gate timers'
    note '[dry-run] enable tenant backup timer only if operator supplied tenant-backup.env; notify-failure@ is a static template invoked by OnFailure'
  fi
}

phase_tls() {
  note 'phase TLS certificate'
  ensure_root
  local host=${RPG_HOST_NAME:-${RPG_TLS_HOSTNAME:-}}
  if [[ -z $host ]]; then
    note 'OPERATOR INPUT REQUIRED: RPG_HOST_NAME (new host DNS name or address for tls/make-self-signed.sh)'
    ((APPLY)) && die 'host name is required for TLS'
    host='<new-host-name>'
  fi
  local deploy_dir=${RPG_DEPLOY_DIR:-/home/ubuntu/rpg-mmo-server}/backend/deploy
  local tls_script="$deploy_dir/tls/make-self-signed.sh" output=${TLS_OUT_DIR:-$deploy_dir/tls/certs}
  if ((APPLY)); then
    if [[ -s $output/tls.crt && -s $output/tls.key && $FORCE == 0 ]]; then
      local check=-checkhost
      [[ ! $host =~ ^[0-9.]+$ && $host != *:* ]] || check=-checkip
      openssl x509 -in "$output/tls.crt" -noout "$check" "$host" >/dev/null || die 'existing TLS certificate does not cover the requested host; use --force only for a planned pin rotation'
      note 'TLS pair already exists; kept for pinned clients (use --force only for a planned certificate rotation)'
      return 0
    fi
    TLS_FORCE=$FORCE TLS_OUT_DIR=$output bash "$tls_script" "$host"
  else
    printf '[dry-run] TLS_OUT_DIR=%q bash %q %q (keep an existing pair; --force rotates certificate)\n' "$output" "$tls_script" "$host"
  fi
}

runner_unit() {
  local user=$1 name=$2 dir=$3
  printf '[Unit]\nDescription=GitHub Actions Runner (Cuvara.%s)\nAfter=network-online.target\n\n[Service]\nExecStart=%s/runsvc.sh\nUser=%s\nWorkingDirectory=%s\nKillMode=process\nKillSignal=SIGTERM\nTimeoutStopSec=5min\n\n[Install]\nWantedBy=multi-user.target\n' "$name" "$dir" "$user" "$dir"
}

configure_runner() {
  local user=$1 dir=$2 name=$3 group=$4 labels=$5 uid=RUNNER_UID arch=x64
  local unit="actions.runner.Cuvara.$name.service" extra=()
  [[ $user != gha-runner ]] || extra=(--no-default-labels)
  if ((APPLY)); then
    uid=$(id -u ghrunner)
    if [[ -f $dir/.runner ]]; then
      jq -e --arg name "$name" --arg group "$group" '.agentName == $name and .poolName == $group and .gitHubUrl == "https://github.com/Cuvara"' "$dir/.runner" >/dev/null || die "existing runner identity differs at $dir; reconcile it in GitHub first"
      note "keep existing registration: $name"
    else
      [[ -n ${GITHUB_RUNNER_TOKEN:-} ]] || die 'GITHUB_RUNNER_TOKEN is required for a new runner (value omitted)'
      [[ ${GITHUB_RUNNER_VERSION:-} =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'set GITHUB_RUNNER_VERSION from the approved release'
      [[ ${GITHUB_RUNNER_SHA256:-} =~ ^[0-9a-fA-F]{64}$ ]] || die 'set GITHUB_RUNNER_SHA256 from the approved release digest'
      case $(uname -m) in x86_64) arch=x64 ;; aarch64|arm64) arch=arm64 ;; *) die 'unsupported runner architecture' ;; esac
      temp_dir
      if [[ ! -f $TEMP_DIR/runner.tgz ]]; then
        curl -fsSL "https://github.com/actions/runner/releases/download/v${GITHUB_RUNNER_VERSION}/actions-runner-linux-${arch}-${GITHUB_RUNNER_VERSION}.tar.gz" -o "$TEMP_DIR/runner.tgz"
        printf '%s  %s\n' "$GITHUB_RUNNER_SHA256" "$TEMP_DIR/runner.tgz" | sha256sum -c - >/dev/null
      fi
      ensure_dir "$dir" 0750 "$user" "$user"
      tar -xzf "$TEMP_DIR/runner.tgz" -C "$dir"
      chown -R "$user:$user" "$dir"
      bash "$dir/bin/installdependencies.sh"
      # config.sh writes into cwd. Never --replace an existing GitHub runner.
      (cd -- "$dir" && action_secret sudo -u "$user" -H ./config.sh --unattended \
        --url https://github.com/Cuvara --token "$GITHUB_RUNNER_TOKEN" --name "$name" \
        --runnergroup "$group" "${extra[@]}" --labels "$labels" --work _work)
    fi
  else
    note "[dry-run] download actions/runner approved GITHUB_RUNNER_VERSION release; verify GITHUB_RUNNER_SHA256; extract as $user in $dir if unregistered"
    note "[dry-run] register $name (group $group; labels $labels; token and output omitted); keep existing .runner"
  fi
  local runner_env='LANG=C.UTF-8'
  if [[ $user == ghrunner ]]; then
    runner_env+="$(printf '\nDOCKER_HOST=unix:///run/user/%s/docker.sock\nACTIONS_RUNNER_HOOK_JOB_STARTED=/home/ghrunner/hooks/job-started.sh\nACTIONS_RUNNER_HOOK_JOB_COMPLETED=/home/ghrunner/hooks/job-completed.sh' "$uid")"
  fi
  write_file "$dir/.env" 0644 "$user" "$user" "$runner_env"
  write_file "$dir/.service" 0644 "$user" "$user" "$unit"
  write_file "/etc/systemd/system/$unit" 0644 root root "$(runner_unit "$user" "$name" "$dir")"
}

phase_runner() {
  note 'phase GitHub Actions runners'
  skip_container 'runner installation, registration, rootless Docker and runner services' && return 0
  configure_runner gha-runner /home/gha-runner/actions-runner oracle-a1-test-cloud test-cloud self-hosted,test-cloud
  configure_runner ghrunner /home/ghrunner/actions-runner-1 cuvara-vm-1 Default "${GITHUB_CI_RUNNER_LABELS:-self-hosted,Linux,X64}"
  configure_runner ghrunner /home/ghrunner/actions-runner-2 cuvara-vm-2 Default "${GITHUB_CI_RUNNER_LABELS:-self-hosted,Linux,X64}"
  action systemctl daemon-reload
  action systemctl enable actions.runner.Cuvara.oracle-a1-test-cloud.service actions.runner.Cuvara.cuvara-vm-1.service
  action systemctl disable actions.runner.Cuvara.cuvara-vm-2.service
  note 'OPERATOR STEP: verify rootless Docker and runner-group workflow restrictions before starting the enabled runner services; second runner stays disabled'
}

copy_source_tree() {
  local source=$1 destination=$2 owner=$3
  if [[ -e $destination/.bootstrap-source-loaded ]]; then
    note "source already loaded at $destination; kept (updates are an operator step)"
    return 0
  fi
  if [[ -d $source ]]; then
    if ((APPLY)); then
      temp_dir
      mkdir -p "$TEMP_DIR/source"
      cp -a "$source"/. "$TEMP_DIR/source/"
    else
      printf '[dry-run] copy source tree %s -> %s (owner %s)\n' "$source" "$destination" "$owner"
    fi
  elif [[ -f $source ]]; then
    if ((APPLY)); then
      temp_dir
      mkdir -p "$TEMP_DIR/source"
      tar --no-same-owner -xf "$source" -C "$TEMP_DIR/source"
    else
      printf '[dry-run] unpack source archive %s -> %s (owner %s)\n' "$source" "$destination" "$owner"
    fi
  else
    die "source does not exist: $source"
  fi
  if ((APPLY)); then
    # Source imports must be Git archives/copies without live environment files.
    [[ -z $(find "$TEMP_DIR/source" -name .env -print -quit) ]] || die 'source import contains .env; supply application secrets through the env phase'
    [[ -z $(find "$destination" -mindepth 1 -maxdepth 1 -print -quit) ]] || die "destination is nonempty: $destination; owner must reconcile existing code"
    cp -a "$TEMP_DIR/source"/. "$destination/"
    chown -R "$owner:$owner" "$destination"
    touch "$destination/.bootstrap-source-loaded"
    rm -rf "$TEMP_DIR/source"
  fi
}

phase_platform() {
  note 'phase StudioHub and hosting-platform directories'
  ensure_root
  ensure_dir /home/ubuntu/studio-hub 0750 ubuntu ubuntu
  ensure_dir /home/ubuntu/studio-hub/secrets 0700 ubuntu ubuntu
  ensure_dir /home/ubuntu/studio-hub/backups 0700 ubuntu ubuntu
  ensure_dir /opt/hosting-platform/control-plane 0750 hp-deploy hp-deploy
  ensure_dir /opt/hosting-platform/control-plane/source 0750 hp-deploy hp-deploy
  local directory
  for directory in /opt/hosting-platform/drill-l13 /opt/hosting-platform/hub-l13 /opt/hosting-platform/toolchain /opt/studiohub-l13-source; do
    ensure_dir "$directory" 0750 ubuntu ubuntu
  done
  ensure_dir /etc/hosting-platform 0700 root root
  ensure_dir /etc/hosting-platform/ssh 0700 root root
  ensure_dir /srv/hosting-builder 0750 hp-deploy hp-deploy
  ensure_dir /srv/hosting-tenants 0750 hp-deploy hp-deploy
  ensure_dir /srv/rpg-mmo-engine 0750 hp-deploy hp-deploy
  ensure_dir /home/hp-deploy/.ssh 0700 hp-deploy hp-deploy
  local template destination
  for template in compose.vm.yaml Caddyfile; do
    destination="/home/ubuntu/studio-hub/$template"
    if [[ -e $destination ]]; then
      note "keep existing $destination; URL/network updates are an operator step"
    else
      copy_file "$SCRIPT_DIR/templates/$template.example" "$destination" 0644 ubuntu ubuntu
    fi
  done
  destination=/opt/hosting-platform/control-plane/compose.yaml
  if [[ -e $destination ]]; then
    note "keep existing $destination; image/source updates are an operator step"
  else
    copy_file "$SCRIPT_DIR/templates/compose.control-plane.yaml.example" "$destination" 0644 root root
  fi
  if [[ -n ${HP_DEPLOY_AUTHORIZED_KEY_FILE:-} ]]; then
    if ((APPLY)); then
      [[ ! -e /home/hp-deploy/.ssh/authorized_keys || $FORCE == 1 ]] || die 'hp-deploy authorized_keys exists; replacement requires --force'
      [[ $(grep -c . "$HP_DEPLOY_AUTHORIZED_KEY_FILE") == 1 ]] || die 'supply exactly one restricted hp-deploy public key'
      grep -q '^no-agent-forwarding,no-port-forwarding,no-X11-forwarding,no-pty ssh-' "$HP_DEPLOY_AUTHORIZED_KEY_FILE" || die 'hp-deploy key must carry the captured forwarding/pty restrictions'
    fi
    copy_file "$HP_DEPLOY_AUTHORIZED_KEY_FILE" /home/hp-deploy/.ssh/authorized_keys 0600 hp-deploy hp-deploy
  else
    note 'OPERATOR STEP: supply HP_DEPLOY_AUTHORIZED_KEY_FILE with the restricted public SSH key; private transport key stays in /etc/hosting-platform/ssh'
  fi
  if [[ -n ${STUDIOHUB_SOURCE:-} ]]; then
    copy_source_tree "$STUDIOHUB_SOURCE" /opt/studiohub-l13-source ubuntu
    if ((APPLY)); then
      [[ -f /opt/studiohub-l13-source/compose.yaml ]] || die 'StudioHub source is missing compose.yaml'
      [[ -e /home/ubuntu/studio-hub/compose.yaml ]] || copy_file /opt/studiohub-l13-source/compose.yaml /home/ubuntu/studio-hub/compose.yaml 0644 ubuntu ubuntu
    else
      note '[dry-run] install compose.yaml from StudioHub source into plain /home/ubuntu/studio-hub deployment directory (no .git/secrets imported)'
    fi
  else
    note 'OPERATOR STEP: supply STUDIOHUB_SOURCE archive/directory; copy reusable single-host compose/Caddy config with the new host values; transfer images with docker save | ssh | docker load'
  fi
  if [[ -n ${HOSTING_PLATFORM_SOURCE:-} ]]; then
    copy_source_tree "$HOSTING_PLATFORM_SOURCE" /opt/hosting-platform/control-plane/source hp-deploy
  else
    note 'OPERATOR STEP: load hosting-platform control-plane source/compose and owner-only build credentials under /opt/hosting-platform; do not put them in git'
  fi
  note 'OPERATOR STEP: clone/register the read-only engine revision in /srv/rpg-mmo-engine; supply hosting-builder and tenant source archives per the hosting-platform deployment record'
}

while (($#)); do
  case $1 in
    --apply) APPLY=1 ;;
    --dry-run) APPLY=0 ;;
    --force) FORCE=1 ;;
    --container) CONTAINER=1 ;;
    --phase) (($# >= 2)) || die '--phase requires a name'; PHASES+=("$2"); shift ;;
    --phase=*) PHASES+=("${1#*=}") ;;
    --env-file) (($# >= 2)) || die '--env-file requires DEST=PRIVATE_FILE'; ENV_FILES+=("$2"); shift ;;
    --render-env) (($# >= 2)) || die '--render-env requires TEMPLATE=DEST'; RENDER_FILES+=("$2"); shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
  shift
done

for phase in "${PHASES[@]}"; do
  case $phase in all|packages|docker|sysctl|users|sudoers|files|tenant-backup|checkout|env|systemd|tls|runner|platform) ;;
    *) die "unknown phase: $phase" ;;
  esac
done

ensure_root
phase_selected packages && phase_packages
phase_selected docker && phase_docker
phase_selected sysctl && phase_sysctl
phase_selected users && phase_users
phase_selected checkout && phase_checkout
phase_selected env && phase_env
phase_selected files && phase_files
phase_selected tenant-backup && phase_tenant_backup
phase_selected sudoers && phase_sudoers
phase_selected systemd && phase_systemd
phase_selected tls && phase_tls
phase_selected runner && phase_runner
phase_selected platform && phase_platform
note "complete ($([[ $APPLY == 1 ]] && echo apply || echo dry-run))"
