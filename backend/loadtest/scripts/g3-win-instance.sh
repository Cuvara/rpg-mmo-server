#!/usr/bin/env bash
# One temporary Windows EC2 instance for the G3 rendered-client soak (R1), created and
# destroyed from Git Bash on the owner's Windows PC with AWS CLI v2.
#
# Usage:
#   scripts/g3-win-instance.sh plan        [--os 2025|2022] [--disk-gib N] [--rdp] [--winrm]
#   scripts/g3-win-instance.sh up          [--os 2025|2022] [--disk-gib N] [--rdp] [--winrm] [--wait-ssh] [--dry-run]
#   scripts/g3-win-instance.sh status      [--show-ip]
#   scripts/g3-win-instance.sh down        [--dry-run]
#   scripts/g3-win-instance.sh verify-down
#   scripts/g3-win-instance.sh vm-udp-rule add|revoke --sg-id sg-... [--port N[-M]] [--dry-run]
#
# What `up` creates (and nothing else): ONE on-demand m7i-flex.large from the latest Windows
# Server English Full Base AMI (public SSM parameter), a gp3 root volume of at most 50 GiB
# (DeleteOnTermination), a new security group rpg-g3-win-soak-sg (TCP 22; 3389 only with --rdp and 5985 only
# with --winrm, each from the caller's current public IP /32 only) and a new key pair
# rpg-g3-win-soak whose private key lives only in ~/.ssh/rpg-g3-win-soak.pem. User data installs
# the OpenSSH Server and authorises that key for Administrator, so
#   ssh -i ~/.ssh/rpg-g3-win-soak.pem Administrator@<public-ip>
# works without RDP. No Elastic IP, no second instance, no purchase.
#
# The caller's public IP is looked up at run time, kept in a shell variable only, and never
# echoed, logged or written to the state file. Any IPv4 address in AWS error text is masked.
#
# State file (no IP): ~/.local/state/rpg-g3-win-soak/state.json (override the directory with
# G3_STATE_DIR). Region is fixed to ap-southeast-2. Pricing: G3_RATE_USD_PER_H, default 0.2071.
#
# `--dry-run` passes --dry-run to every mutating EC2 call. A dependency that a dry run cannot
# create (the security group, the key pair) makes the later calls "not validated", not failed;
# a missing permission (UnauthorizedOperation) fails.
set -euo pipefail

# Git Bash rewrites arguments that start with "/" (for example /aws/service/... and /dev/sda1)
# into Windows paths. Switch that off for every child process.
export MSYS_NO_PATHCONV=1
export MSYS2_ARG_CONV_EXCL='*'

REGION="ap-southeast-2"
NAME="rpg-g3-win-soak"
PURPOSE="R1"
SG_NAME="rpg-g3-win-soak-sg"
KEY_NAME="rpg-g3-win-soak"
PEM="${HOME}/.ssh/rpg-g3-win-soak.pem"
INSTANCE_TYPE="m7i-flex.large"
RATE_USD_PER_H="${G3_RATE_USD_PER_H:-0.2071}"
MAX_DISK_GIB=50
RULE_DESC="temp-g3-win-soak" # description of the rules this script owns on the VM security group
MAX_UDP_SPAN=256             # widest UDP port range vm-udp-rule will open
LIVE_STATES="pending,running,shutting-down,stopping,stopped"
STATE_DIR="${G3_STATE_DIR:-${HOME}/.local/state/rpg-g3-win-soak}"
STATE_FILE="${STATE_DIR}/state.json"
STATE_KEYS=(region instance_type ami_id instance_id volume_id sg_id key_name launch_time down_time terminated_time vm_sg_id vm_udp_ports)

OS_VERSION="2025"
DISK_GIB=50
WITH_WINRM=0
WITH_RDP=0
WAIT_SSH=0
SHOW_IP=0
DRY_RUN=0
SG_ID_ARG=""
PORT_ARG=""
MY_IP=""
AWS_OUT=""
AWS_ERR=""

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

# Replace every IPv4 literal on stdin with x.x.x.x.
mask() { sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/x.x.x.x/g'; }

usage() { sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; }

# ---------------------------------------------------------------- aws helpers

# Run aws in the current shell. Sets AWS_OUT (stdout, CR stripped) and AWS_ERR (stderr, CR
# stripped, IPv4 masked). Returns aws's exit code. Nothing is printed.
aws_try() {
	local o e rc=0
	o=$(mktemp)
	e=$(mktemp)
	aws --region "$REGION" --no-cli-pager "$@" >"$o" 2>"$e" || rc=$?
	AWS_OUT=$(tr -d '\r' <"$o")
	AWS_ERR=$(tr -d '\r' <"$e" | mask)
	rm -f "$o" "$e"
	return "$rc"
}

# Run aws, print stdout; on failure print the masked error and return its exit code. Use inside
# $(...) for read-only calls.
aws_() {
	local rc=0
	aws_try "$@" || rc=$?
	if [ -n "$AWS_OUT" ]; then printf '%s\n' "$AWS_OUT"; fi
	if [ "$rc" -ne 0 ]; then printf '%s\n' "$AWS_ERR" >&2; fi
	return "$rc"
}

# Run a mutating EC2 call in the current shell. Result in AWS_OUT. With --dry-run the call
# carries --dry-run and one result line is printed; AWS_OUT is empty.
mut() {
	local label=$1
	shift
	if [ "$DRY_RUN" = 1 ]; then
		aws_try "$@" --dry-run || true
		AWS_OUT=""
		if printf '%s' "$AWS_ERR" | grep -q 'DryRunOperation'; then
			say "  [dry-run] ${label}: permitted"
			return 0
		fi
		if printf '%s' "$AWS_ERR" | grep -q 'UnauthorizedOperation'; then
			say "  [dry-run] ${label}: DENIED (missing IAM permission)"
			return 1
		fi
		say "  [dry-run] ${label}: not validated (a resource it needs does not exist in a dry run)"
		return 0
	fi
	if ! aws_try "$@"; then
		printf 'error: %s failed: %s\n' "$label" "$AWS_ERR" >&2
		return 1
	fi
}

need_tools() {
	local t
	for t in aws curl ssh-keygen date awk sed grep tr mktemp; do
		command -v "$t" >/dev/null 2>&1 || die "required tool not found: $t"
	done
}

need_aws() {
	aws_try sts get-caller-identity --query Account --output text ||
		die "AWS credentials are not usable (${AWS_ERR:-no output}). Run: aws sts get-caller-identity"
	say "aws: credentials ok, account ...${AWS_OUT: -4}, region ${REGION}"
}

now_utc() { date -u +%Y-%m-%dT%H:%M:%SZ; }
epoch() { date -u -d "$1" +%s; }
hours_between() { awk -v s="$1" -v e="$2" 'BEGIN { printf "%.4f", (e - s) / 3600 }'; }
cost_of() { awk -v h="$1" -v r="$RATE_USD_PER_H" 'BEGIN { printf "%.2f", h * r }'; }

# ---------------------------------------------------------------- state file

state_get() {
	[ -f "$STATE_FILE" ] || return 0
	sed -n "/^[[:space:]]*\"$1\":/{s/^[^:]*: *\"\\([^\"]*\\)\".*/\\1/;p;q}" "$STATE_FILE"
}

# state_set key value [key value ...]: rewrite the whole file, one key per line, no IP.
state_set() {
	local -A cur=()
	local k tmp n i sep
	for k in "${STATE_KEYS[@]}"; do cur[$k]=$(state_get "$k"); done
	while [ $# -ge 2 ]; do
		cur[$1]=$2
		shift 2
	done
	mkdir -p "$STATE_DIR"
	tmp="${STATE_FILE}.tmp"
	n=${#STATE_KEYS[@]}
	i=0
	{
		printf '{\n'
		for k in "${STATE_KEYS[@]}"; do
			i=$((i + 1))
			sep=","
			if [ "$i" -eq "$n" ]; then sep=""; fi
			printf '  "%s": "%s"%s\n' "$k" "${cur[$k]}" "$sep"
		done
		printf '}\n'
	} >"$tmp"
	mv -f "$tmp" "$STATE_FILE"
}

# ---------------------------------------------------------------- lookups

# Instance ids tagged Name=rpg-g3-win-soak that are not terminated, space separated.
live_instances() {
	local out
	out=$(aws_ ec2 describe-instances \
		--filters "Name=tag:Name,Values=${NAME}" "Name=instance-state-name,Values=${LIVE_STATES}" \
		--query 'Reservations[].Instances[].InstanceId' --output text) || return 1
	printf '%s' "$out" | tr '\t' ' '
}

sg_ids_by_name() {
	local out
	out=$(aws_ ec2 describe-security-groups \
		--filters "Name=group-name,Values=${SG_NAME}" --query 'SecurityGroups[].GroupId' --output text) || return 1
	printf '%s' "$out" | tr '\t' ' '
}

key_ids_by_name() {
	local out
	out=$(aws_ ec2 describe-key-pairs \
		--filters "Name=key-name,Values=${KEY_NAME}" --query 'KeyPairs[].KeyPairId' --output text) || return 1
	printf '%s' "$out" | tr '\t' ' '
}

# Volumes carrying both tags, as "id state" lines. A volume in state "deleting" is on its way out.
tagged_volumes() {
	aws_ ec2 describe-volumes \
		--filters "Name=tag:Name,Values=${NAME}" "Name=tag:Purpose,Values=${PURPOSE}" \
		--query 'Volumes[].[VolumeId,State]' --output text | tr '\t' ' '
}

resolve_myip() {
	local ip
	ip=$(curl -fsS --max-time 10 https://checkip.amazonaws.com 2>/dev/null | tr -d '[:space:]') || ip=""
	if ! printf '%s' "$ip" | grep -Eq '^([0-9]{1,3}\.){3}[0-9]{1,3}$'; then
		die "could not look up the caller's public IPv4 address (https://checkip.amazonaws.com)"
	fi
	MY_IP=$ip
}

# Sets AMI_ID AMI_NAME ROOT_DEV VPC_ID SUBNET_ID AZ OS_USED.
resolve_launch_params() {
	local param try out offered az sub
	OS_USED=""
	AMI_ID=""
	for try in "$OS_VERSION" 2022; do
		param="/aws/service/ami-windows-latest/Windows_Server-${try}-English-Full-Base"
		if aws_try ssm get-parameter --name "$param" --query Parameter.Value --output text; then
			AMI_ID=$AWS_OUT
			OS_USED=$try
			break
		fi
		if [ "$try" = 2022 ]; then break; fi
		warn "SSM parameter for Windows Server ${try} not readable (${AWS_ERR}); trying 2022"
	done
	[ -n "$AMI_ID" ] || die "no Windows Server AMI found through the public SSM parameters"
	out=$(aws_ ec2 describe-images --image-ids "$AMI_ID" --query 'Images[0].[RootDeviceName,Name]' --output text) ||
		die "cannot describe ${AMI_ID}"
	ROOT_DEV=$(printf '%s' "$out" | cut -f1)
	AMI_NAME=$(printf '%s' "$out" | cut -f2)
	VPC_ID=$(aws_ ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text) ||
		die "cannot describe the default VPC"
	if [ -z "$VPC_ID" ] || [ "$VPC_ID" = None ]; then die "no default VPC in ${REGION}"; fi
	offered=$(aws_ ec2 describe-instance-type-offerings --location-type availability-zone \
		--filters "Name=instance-type,Values=${INSTANCE_TYPE}" --query 'InstanceTypeOfferings[].Location' --output text) ||
		die "cannot read instance type offerings"
	[ -n "$offered" ] || die "${INSTANCE_TYPE} is not offered in ${REGION}"
	SUBNET_ID=""
	AZ=""
	while IFS=$'\t' read -r az sub; do
		[ -n "$az" ] || continue
		case " $(printf '%s' "$offered" | tr '\t' ' ') " in
		*" ${az} "*)
			SUBNET_ID=$sub
			AZ=$az
			break
			;;
		esac
	done < <(aws_ ec2 describe-subnets \
		--filters "Name=vpc-id,Values=${VPC_ID}" Name=default-for-az,Values=true \
		--query 'sort_by(Subnets[?MapPublicIpOnLaunch==`true`], &AvailabilityZone)[].[AvailabilityZone,SubnetId]' --output text)
	[ -n "$SUBNET_ID" ] || die "no default public subnet in an AZ that offers ${INSTANCE_TYPE}"
}

# Refuse when anything from a previous run is still around.
guard_clean() {
	local ids sgs keys
	ids=$(live_instances) || die "cannot list instances"
	if [ -n "$ids" ]; then
		die "instance(s) tagged Name=${NAME} already exist and are not terminated: ${ids}. Run: $0 down"
	fi
	sgs=$(sg_ids_by_name) || die "cannot list security groups"
	if [ -n "$sgs" ]; then die "security group ${SG_NAME} already exists (${sgs}). Run: $0 down"; fi
	keys=$(key_ids_by_name) || die "cannot list key pairs"
	if [ -n "$keys" ]; then die "key pair ${KEY_NAME} already exists. Run: $0 down"; fi
	if [ -e "$PEM" ]; then die "${PEM} already exists. Run: $0 down (it removes the pem), or delete it yourself"; fi
	say "guard: no live instance, security group, key pair or pem from an earlier run"
}

# ---------------------------------------------------------------- user data

render_user_data() {
	local pubkey=$1
	cat <<EOF
<powershell>
\$ErrorActionPreference = 'Stop'
Start-Transcript -Path 'C:\\ProgramData\\g3-userdata.log' -Append | Out-Null
try {
    # OpenSSH Server capability (retry: Features on Demand downloads can flake right after boot).
    for (\$i = 1; \$i -le 5; \$i++) {
        try {
            \$cap = Get-WindowsCapability -Online | Where-Object { \$_.Name -like 'OpenSSH.Server*' } | Select-Object -First 1
            if (-not \$cap) {
                # Windows Server 2025 ships sshd preinstalled; older images list it as a capability.
                if (Get-Service -Name sshd -ErrorAction SilentlyContinue) { break }
                throw 'no OpenSSH.Server capability row and no sshd service'
            }
            if (\$cap.State -ne 'Installed') { Add-WindowsCapability -Online -Name \$cap.Name | Out-Null }
            break
        } catch {
            if (\$i -eq 5) { throw }
            Start-Sleep -Seconds 20
        }
    }
    Set-Service -Name sshd -StartupType Automatic
    Start-Service sshd
    # Windows Server 2025 ships this rule already, but disabled: enable it for every profile either way.
    if (Get-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -ErrorAction SilentlyContinue) {
        Set-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -Enabled True -Profile Any -Action Allow
    } else {
        New-NetFirewallRule -Name 'OpenSSH-Server-In-TCP' -DisplayName 'OpenSSH Server (sshd)' -Enabled True -Profile Any -Direction Inbound -Protocol TCP -Action Allow -LocalPort 22 | Out-Null
    }
    New-ItemProperty -Path 'HKLM:\\SOFTWARE\\OpenSSH' -Name DefaultShell -Value 'C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe' -PropertyType String -Force | Out-Null
    # Administrators authorise through this file, not through ~\\.ssh\\authorized_keys.
    \$keyFile = Join-Path \$env:ProgramData 'ssh\\administrators_authorized_keys'
    Set-Content -Path \$keyFile -Value '${pubkey}' -Encoding ascii
    icacls.exe \$keyFile /inheritance:r /grant 'Administrators:F' /grant 'SYSTEM:F' | Out-Null
    Restart-Service sshd
    Write-Output 'g3-userdata: done'
} finally {
    Stop-Transcript | Out-Null
}
</powershell>
EOF
}

# ---------------------------------------------------------------- plan

cmd_plan() {
	need_tools
	need_aws
	resolve_myip
	resolve_launch_params
	local ids sgs keys
	ids=$(live_instances) || die "cannot list instances"
	sgs=$(sg_ids_by_name) || die "cannot list security groups"
	keys=$(key_ids_by_name) || die "cannot list key pairs"
	say ""
	say "PLAN (no AWS resource is created by this command)"
	say "  region           : ${REGION}"
	say "  instance         : 1 x ${INSTANCE_TYPE} on-demand, tags Name=${NAME} Purpose=${PURPOSE}"
	say "  AMI              : ${AMI_ID} (Windows Server ${OS_USED} English Full Base: ${AMI_NAME})"
	say "  root volume      : ${ROOT_DEV}, gp3, ${DISK_GIB} GiB, DeleteOnTermination=true, tags as above"
	say "  network          : default VPC ${VPC_ID}, default subnet ${SUBNET_ID} (${AZ}), auto-assigned public IP"
	say "  security group   : new ${SG_NAME}, inbound TCP 22$([ "$WITH_RDP" = 1 ] && printf ' and 3389')$([ "$WITH_WINRM" = 1 ] && printf ' and 5985') from <caller public IP>/32 only"
	say "                     (caller IP looked up at run time, not shown)"
	say "  key pair         : new ${KEY_NAME}, private key -> ${PEM} (chmod 600, never printed)"
	say "  user data        : install + start OpenSSH Server, firewall rule, PowerShell default shell,"
	say "                     authorise the key pair for Administrator"
	say "  metadata         : IMDSv2 required"
	say "  state file       : ${STATE_FILE} (instance id, SG id, key name, volume id, launch time; no IP)"
	say "  cost             : ${RATE_USD_PER_H} USD/h on demand; a 1 h soak plus ~25 min setup is about $(cost_of 1.5) USD"
	say ""
	say "GUARDS"
	say "  live instances tagged Name=${NAME}  : ${ids:-none}"
	say "  security group ${SG_NAME}            : ${sgs:-none}"
	say "  key pair ${KEY_NAME}                 : ${keys:-none}"
	if [ -e "$PEM" ]; then say "  local pem                           : EXISTS (up would refuse)"; else say "  local pem                           : none"; fi
	if [ -n "$ids$sgs$keys" ] || [ -e "$PEM" ]; then
		say "  => up would REFUSE until $0 down has run"
	else
		say "  => up would proceed"
	fi
}

# ---------------------------------------------------------------- up

NEW_SG=""
NEW_KEY=0
UP_PHASE=""
UD_FILE=""

rollback_up() {
	local rc=$?
	trap - EXIT
	if [ -n "$UD_FILE" ]; then rm -f "$UD_FILE"; fi
	if [ "$UP_PHASE" = creating ]; then
		warn "up failed before launch: rolling back what this run created"
		if [ -n "$NEW_SG" ]; then
			aws_try ec2 delete-security-group --group-id "$NEW_SG" || warn "could not delete ${NEW_SG}: ${AWS_ERR}"
		fi
		if [ "$NEW_KEY" = 1 ]; then
			aws_try ec2 delete-key-pair --key-name "$KEY_NAME" || warn "could not delete key pair: ${AWS_ERR}"
			rm -f "$PEM"
		fi
	elif [ "$UP_PHASE" = launched ] && [ "$rc" -ne 0 ]; then
		warn "up failed after the instance was launched. It may be running and billing. Run: $0 status ; $0 down"
	fi
	exit "$rc"
}

cmd_up() {
	need_tools
	need_aws
	guard_clean
	resolve_myip
	resolve_launch_params

	local pubkey tag_sg tag_key tag_inst tag_vol token ud_path inst_id vol_id sg_id perms
	tag_key="ResourceType=key-pair,Tags=[{Key=Name,Value=${KEY_NAME}},{Key=Purpose,Value=${PURPOSE}}]"
	tag_sg="ResourceType=security-group,Tags=[{Key=Name,Value=${SG_NAME}},{Key=Purpose,Value=${PURPOSE}}]"
	tag_inst="ResourceType=instance,Tags=[{Key=Name,Value=${NAME}},{Key=Purpose,Value=${PURPOSE}}]"
	tag_vol="ResourceType=volume,Tags=[{Key=Name,Value=${NAME}},{Key=Purpose,Value=${PURPOSE}}]"
	token="g3win-$(date -u +%Y%m%d%H%M%S)-$$"

	if [ "$DRY_RUN" = 1 ]; then
		say "DRY RUN: validating permissions only, nothing is created"
		pubkey="ssh-rsa DRYRUN"
		mut "create-key-pair" ec2 create-key-pair --key-name "$KEY_NAME" --key-type rsa --key-format pem --tag-specifications "$tag_key"
		mut "create-security-group" ec2 create-security-group --group-name "$SG_NAME" \
			--description "G3 Windows soak client host (temporary)" --vpc-id "$VPC_ID" --tag-specifications "$tag_sg"
		sg_id="sg-00000000000000000"
	else
		UP_PHASE=creating
		trap rollback_up EXIT
		umask 077
		mkdir -p "$(dirname "$PEM")"
		# The key material goes straight into the pem file and is never printed.
		mut "create-key-pair" ec2 create-key-pair --key-name "$KEY_NAME" --key-type rsa --key-format pem \
			--tag-specifications "$tag_key" --query KeyMaterial --output text || exit 1
		NEW_KEY=1
		printf '%s\n' "$AWS_OUT" >"$PEM"
		AWS_OUT=""
		chmod 600 "$PEM"
		pubkey=$(ssh-keygen -y -f "$PEM") || die "cannot derive the public key from ${PEM}"
		mut "create-security-group" ec2 create-security-group --group-name "$SG_NAME" \
			--description "G3 Windows soak client host (temporary)" --vpc-id "$VPC_ID" \
			--tag-specifications "$tag_sg" --query GroupId --output text || exit 1
		sg_id=$AWS_OUT
		NEW_SG=$sg_id
	fi

	# RDP stays closed by default: a remote-desktop session is a session for preflight P1.
	perms=("IpProtocol=tcp,FromPort=22,ToPort=22,IpRanges=[{CidrIp=${MY_IP}/32,Description=g3-win-soak-ssh}]")
	if [ "$WITH_RDP" = 1 ]; then
		perms+=("IpProtocol=tcp,FromPort=3389,ToPort=3389,IpRanges=[{CidrIp=${MY_IP}/32,Description=g3-win-soak-rdp}]")
	fi
	if [ "$WITH_WINRM" = 1 ]; then
		perms+=("IpProtocol=tcp,FromPort=5985,ToPort=5985,IpRanges=[{CidrIp=${MY_IP}/32,Description=g3-win-soak-winrm}]")
	fi
	mut "authorize-security-group-ingress" ec2 authorize-security-group-ingress --group-id "$sg_id" --ip-permissions "${perms[@]}" || exit 1

	UD_FILE=$(mktemp)
	render_user_data "$pubkey" >"$UD_FILE"
	ud_path=$UD_FILE
	if command -v cygpath >/dev/null 2>&1; then ud_path=$(cygpath -m "$UD_FILE"); fi

	mut "run-instances" ec2 run-instances --image-id "$AMI_ID" --instance-type "$INSTANCE_TYPE" --count 1 \
		--key-name "$KEY_NAME" --security-group-ids "$sg_id" --subnet-id "$SUBNET_ID" \
		--block-device-mappings "DeviceName=${ROOT_DEV},Ebs={VolumeSize=${DISK_GIB},VolumeType=gp3,DeleteOnTermination=true}" \
		--metadata-options HttpTokens=required,HttpEndpoint=enabled \
		--tag-specifications "$tag_inst" "$tag_vol" --user-data "file://${ud_path}" \
		--client-token "$token" --query 'Instances[0].InstanceId' --output text || exit 1

	if [ "$DRY_RUN" = 1 ]; then
		rm -f "$UD_FILE"
		UD_FILE=""
		say "DRY RUN done. Nothing was created."
		return 0
	fi

	inst_id=$AWS_OUT
	UP_PHASE=launched
	say "launched ${inst_id}; waiting for state running"
	aws_try ec2 wait instance-running --instance-ids "$inst_id" || die "instance did not reach running: ${AWS_ERR}"
	aws_try ec2 describe-instances --instance-ids "$inst_id" \
		--query 'Reservations[0].Instances[0].[LaunchTime,BlockDeviceMappings[0].Ebs.VolumeId]' --output text ||
		die "cannot describe ${inst_id}: ${AWS_ERR}"
	local launch_time
	launch_time=$(printf '%s' "$AWS_OUT" | cut -f1)
	vol_id=$(printf '%s' "$AWS_OUT" | cut -f2)
	state_set region "$REGION" instance_type "$INSTANCE_TYPE" ami_id "$AMI_ID" instance_id "$inst_id" \
		volume_id "$vol_id" sg_id "$sg_id" key_name "$KEY_NAME" launch_time "$launch_time" \
		down_time "" terminated_time "" vm_sg_id "" vm_udp_ports ""
	UP_PHASE=done
	trap - EXIT
	rm -f "$UD_FILE"
	UD_FILE=""

	say ""
	say "UP: ${inst_id} running (${INSTANCE_TYPE}, Windows Server ${OS_USED}, ${AZ}), launch time ${launch_time}"
	say "  security group ${sg_id}, volume ${vol_id}, key pair ${KEY_NAME}"
	say "  state file ${STATE_FILE}"
	say "  First boot and the OpenSSH install take about 5-15 minutes. Then:"
	say "    ssh -i ${PEM} Administrator@\$($0 status --show-ip | sed -n 's/^public ip *: //p')"
	say "  Billing runs from now: ${RATE_USD_PER_H} USD/h. Stop it with: $0 down"
	if [ "$WAIT_SSH" = 1 ]; then wait_ssh "$inst_id"; fi
}

wait_ssh() {
	local inst_id=$1 ip n=0
	ip=$(aws_ ec2 describe-instances --instance-ids "$inst_id" \
		--query 'Reservations[0].Instances[0].PublicIpAddress' --output text) || die "cannot read the public IP"
	say "waiting for SSH (up to 30 min)"
	while [ "$n" -lt 90 ]; do
		if ssh -i "$PEM" -o BatchMode=yes -o ConnectTimeout=8 -o IdentitiesOnly=yes \
			-o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/dev/null \
			"Administrator@${ip}" 'hostname' >/dev/null 2>&1; then
			say "SSH ready"
			return 0
		fi
		n=$((n + 1))
		sleep 20
	done
	warn "SSH is not ready after 30 min. The instance is running and billing: check the console output, or run $0 down"
	return 3
}

# ---------------------------------------------------------------- status

# Prints "state launch_time end_time" for the newest instance tagged Name=rpg-g3-win-soak,
# where end_time is the termination time for a terminated instance and empty otherwise.
newest_instance_line() {
	aws_ ec2 describe-instances --filters "Name=tag:Name,Values=${NAME}" \
		--query 'sort_by(Reservations[].Instances[], &LaunchTime)[-1].[InstanceId,State.Name,LaunchTime,InstanceType,Placement.AvailabilityZone,PublicIpAddress,StateTransitionReason]' \
		--output text
}

end_epoch_for() { # state, transition reason -> epoch of the end of billing, or "" while live
	local st=$1 reason=$2 ts down
	case "$st" in
	terminated | shutting-down)
		ts=$(printf '%s' "$reason" | sed -n 's/.*(\(.*\) GMT).*/\1/p')
		if [ -n "$ts" ]; then
			epoch "${ts} UTC"
			return 0
		fi
		down=$(state_get down_time)
		if [ -n "$down" ]; then
			epoch "$down"
			return 0
		fi
		date -u +%s
		;;
	*) printf '' ;;
	esac
}

cmd_status() {
	need_tools
	need_aws
	local line id st launch reason itype az ip end now hrs
	line=$(newest_instance_line) || die "cannot list instances"
	if [ -z "$line" ] || [ "$line" = None ]; then
		say "instance: none tagged Name=${NAME}"
	else
		IFS=$'\t' read -r id st launch itype az ip reason <<<"$line"
		now=$(date -u +%s)
		end=$(end_epoch_for "$st" "$reason")
		if [ -z "$end" ]; then end=$now; fi
		hrs=$(hours_between "$(epoch "$launch")" "$end")
		say "instance        : ${id}"
		say "state           : ${st}"
		say "type / zone     : ${itype} / ${az}"
		say "launch time     : ${launch}"
		say "instance-hours  : ${hrs} (cost ~ $(cost_of "$hrs") USD at ${RATE_USD_PER_H} USD/h)$([ "$st" = terminated ] || printf ' so far')"
		if [ "$SHOW_IP" = 1 ]; then
			if [ -n "$ip" ] && [ "$ip" != None ]; then say "public ip       : ${ip}"; else say "public ip       : none"; fi
		else
			say "public ip       : hidden (pass --show-ip)"
		fi
		if [ "$st" = running ]; then
			aws_try ec2 describe-instance-status --instance-ids "$id" \
				--query 'InstanceStatuses[0].[InstanceStatus.Status,SystemStatus.Status]' --output text || true
			if [ -n "$AWS_OUT" ] && [ "$AWS_OUT" != None ]; then
				say "status checks   : instance=$(printf '%s' "$AWS_OUT" | cut -f1) system=$(printf '%s' "$AWS_OUT" | cut -f2)"
			fi
		fi
	fi
	say "security group  : $(sg_ids_by_name || true)"
	say "key pair        : $(key_ids_by_name || true)"
	if [ -e "$PEM" ]; then say "local pem       : present"; else say "local pem       : absent"; fi
}

# ---------------------------------------------------------------- vm-udp-rule

parse_ports() { # sets PORT_FROM PORT_TO from "N" or "N-M"
	local p=$1
	printf '%s' "$p" | grep -Eq '^[0-9]+(-[0-9]+)?$' || die "--port must be N or N-M"
	PORT_FROM=${p%%-*}
	PORT_TO=${p##*-}
	if [ "$PORT_FROM" -lt 1 ] || [ "$PORT_TO" -gt 65535 ] || [ "$PORT_FROM" -gt "$PORT_TO" ]; then
		die "--port out of range (1-65535, from <= to)"
	fi
	if [ $((PORT_TO - PORT_FROM + 1)) -gt "$MAX_UDP_SPAN" ]; then
		die "--port spans more than ${MAX_UDP_SPAN} ports; open the KCP range of one game server only"
	fi
}

check_sg_arg() {
	[ -n "$SG_ID_ARG" ] || die "--sg-id sg-... is required"
	printf '%s' "$SG_ID_ARG" | grep -Eq '^sg-[0-9a-f]{8,17}$' || die "--sg-id is not a security group id"
	if [ "$SG_ID_ARG" = "$(state_get sg_id)" ]; then die "--sg-id is the client host's own security group; give the test VM's"; fi
}

vm_rule_add() {
	need_tools
	need_aws
	check_sg_arg
	[ -n "$PORT_ARG" ] || die "--port N[-M] is required for add"
	parse_ports "$PORT_ARG"
	local id ip
	id=$(live_instances) || die "cannot list instances"
	[ -n "$id" ] || die "no live ${NAME} instance: run $0 up first"
	case "$id" in *" "*) die "more than one live instance: ${id}" ;; esac
	ip=$(aws_ ec2 describe-instances --instance-ids "$id" --query 'Reservations[0].Instances[0].PublicIpAddress' --output text) ||
		die "cannot read the instance public IP"
	if [ -z "$ip" ] || [ "$ip" = None ]; then die "the instance has no public IP yet"; fi
	if [ "$DRY_RUN" != 1 ]; then
		if aws_try ec2 authorize-security-group-ingress --group-id "$SG_ID_ARG" \
			--ip-permissions "IpProtocol=udp,FromPort=${PORT_FROM},ToPort=${PORT_TO},IpRanges=[{CidrIp=${ip}/32,Description=${RULE_DESC}}]"; then
			say "added: UDP ${PORT_FROM}-${PORT_TO} on ${SG_ID_ARG} from the client instance /32 (description ${RULE_DESC})"
		elif printf '%s' "$AWS_ERR" | grep -q 'InvalidPermission.Duplicate'; then
			say "already present: UDP ${PORT_FROM}-${PORT_TO} on ${SG_ID_ARG} from the client instance /32 (left unchanged)"
		else
			die "authorize-security-group-ingress failed: ${AWS_ERR}"
		fi
		state_set vm_sg_id "$SG_ID_ARG" vm_udp_ports "${PORT_FROM}-${PORT_TO}"
	else
		mut "authorize-security-group-ingress (udp ${PORT_FROM}-${PORT_TO})" ec2 authorize-security-group-ingress \
			--group-id "$SG_ID_ARG" \
			--ip-permissions "IpProtocol=udp,FromPort=${PORT_FROM},ToPort=${PORT_TO},IpRanges=[{CidrIp=${ip}/32,Description=${RULE_DESC}}]" || exit 1
	fi
}

# Revoke only inbound UDP rules whose description is exactly temp-g3-win-soak. The rule described
# temp-run-lead-2026-12-15 (and every other rule) is never matched, so it is never touched.
vm_rule_revoke() {
	local sg=$1 portfilter=${2:-} ids="" rid from to
	local rows
	rows=$(aws_ ec2 describe-security-group-rules --filters "Name=group-id,Values=${sg}" \
		--query 'SecurityGroupRules[?IsEgress==`false` && IpProtocol==`udp` && Description==`'"${RULE_DESC}"'`].[SecurityGroupRuleId,FromPort,ToPort]' \
		--output text) || {
		warn "cannot read the rules of ${sg}"
		return 1
	}
	if [ -n "$portfilter" ]; then parse_ports "$portfilter"; fi
	while IFS=$'\t' read -r rid from to; do
		[ -n "$rid" ] || continue
		if [ -n "$portfilter" ] && { [ "$from" != "$PORT_FROM" ] || [ "$to" != "$PORT_TO" ]; }; then continue; fi
		ids="${ids} ${rid}"
	done <<<"$rows"
	if [ -z "$ids" ]; then
		say "revoke: no matching inbound UDP rule described ${RULE_DESC} on ${sg}"
		return 0
	fi
	# shellcheck disable=SC2086 # ids are sgr-... tokens, split on purpose
	mut "revoke-security-group-ingress (${ids# })" ec2 revoke-security-group-ingress --group-id "$sg" --security-group-rule-ids $ids || return 1
	if [ "$DRY_RUN" != 1 ]; then
		say "revoked:${ids} on ${sg}"
		# A port-filtered revoke can leave other rules owned by this script on the SG.
		# Keep tracking the SG until a fresh, unfiltered read confirms all are gone.
		rows=$(aws_ ec2 describe-security-group-rules --filters "Name=group-id,Values=${sg}" \
			--query 'SecurityGroupRules[?IsEgress==`false` && IpProtocol==`udp` && Description==`'"${RULE_DESC}"'`].[SecurityGroupRuleId,FromPort,ToPort]' \
			--output text) || {
			warn "cannot confirm remaining rules on ${sg}; cleanup tracking retained"
			return 1
		}
		if [ -n "$rows" ]; then
			if [ "$(state_get vm_sg_id)" = "$sg" ]; then
				state_set vm_udp_ports "$(printf '%s\n' "$rows" | awk '{ printf "%s%s-%s", sep, $2, $3; sep="," }')"
			fi
			warn "inbound UDP rules described ${RULE_DESC} remain on ${sg}; cleanup tracking retained; revoke again without --port"
		elif [ "$(state_get vm_sg_id)" = "$sg" ]; then
			state_set vm_sg_id "" vm_udp_ports ""
		fi
	fi
}

cmd_vm_udp_rule() {
	local action=${1:-}
	need_tools
	case "$action" in
	add) vm_rule_add ;;
	revoke)
		need_aws
		check_sg_arg
		vm_rule_revoke "$SG_ID_ARG" "$PORT_ARG"
		;;
	*) die "vm-udp-rule needs add or revoke" ;;
	esac
}

# ---------------------------------------------------------------- down

cmd_down() {
	need_tools
	need_aws
	local ids sgs s vm_sg n vols vid vst pending
	ids=$(live_instances) || die "cannot list instances"
	vm_sg=$(state_get vm_sg_id)
	if [ -n "$vm_sg" ]; then
		say "revoking the temporary UDP rule on ${vm_sg}"
		vm_rule_revoke "$vm_sg" "" || warn "the UDP rule on ${vm_sg} was not revoked; run: $0 vm-udp-rule revoke --sg-id ${vm_sg}"
	fi

	if [ -n "$ids" ]; then
		say "terminating ${ids}"
		# shellcheck disable=SC2086 # ids are i-... tokens, split on purpose
		mut "terminate-instances" ec2 terminate-instances --instance-ids $ids || exit 1
		if [ "$DRY_RUN" != 1 ]; then
			state_set down_time "$(now_utc)"
			say "waiting for instance-terminated"
			# shellcheck disable=SC2086
			aws_try ec2 wait instance-terminated --instance-ids $ids ||
				aws_try ec2 wait instance-terminated --instance-ids $ids ||
				die "instance did not reach terminated: ${AWS_ERR}. Run $0 down again"
			state_set terminated_time "$(now_utc)"
		fi
	else
		say "no live instance tagged Name=${NAME}"
	fi

	# Security group: retry while the instance's network interface is still going away.
	sgs=$(sg_ids_by_name) || die "cannot list security groups"
	for s in $sgs; do
		if [ "$DRY_RUN" = 1 ]; then
			mut "delete-security-group ${s}" ec2 delete-security-group --group-id "$s" || exit 1
			continue
		fi
		n=0
		while :; do
			if aws_try ec2 delete-security-group --group-id "$s"; then
				say "deleted security group ${s}"
				break
			fi
			case "$AWS_ERR" in
			*InvalidGroup.NotFound*) break ;;
			*DependencyViolation*) ;;
			*)
				warn "cannot delete security group ${s}: ${AWS_ERR}"
				break
				;;
			esac
			n=$((n + 1))
			if [ "$n" -ge 60 ]; then
				warn "security group ${s} still in use after 10 min"
				break
			fi
			sleep 10
		done
	done

	# Key pair and local pem.
	mut "delete-key-pair" ec2 delete-key-pair --key-name "$KEY_NAME" || warn "could not delete key pair ${KEY_NAME}"
	if [ "$DRY_RUN" = 1 ]; then
		if [ -e "$PEM" ]; then say "  [dry-run] would delete ${PEM}"; fi
		say "DRY RUN done. Nothing was changed."
		return 0
	fi
	if [ -e "$PEM" ]; then
		rm -f "$PEM"
		say "deleted ${PEM}"
	fi

	# Volumes tagged Name+Purpose: normally gone with the instance (DeleteOnTermination).
	n=0
	while [ "$n" -lt 18 ]; do
		vols=$(tagged_volumes) || die "cannot list volumes"
		pending=0
		while read -r vid vst; do
			[ -n "$vid" ] || continue
			case "$vst" in
			available)
				mut "delete-volume ${vid}" ec2 delete-volume --volume-id "$vid" || warn "could not delete ${vid}"
				say "deleted volume ${vid}"
				pending=1
				;;
			deleting) ;;
			*) pending=1 ;;
			esac
		done <<<"$vols"
		if [ "$pending" = 0 ]; then break; fi
		n=$((n + 1))
		sleep 10
	done
	say ""
	cmd_verify_down
}

# ---------------------------------------------------------------- verify-down

row() { printf '%-46s %-5s %s\n' "$1" "$2" "$3"; }

cmd_verify_down() {
	need_tools
	need_aws
	local fails=0 ids sgs keys vols bad vm_sg left eips
	local line id st launch reason end hrs

	say "verify-down (${REGION})"
	row "CHECK" "RESULT" "DETAIL"

	ids=$(live_instances) || die "cannot list instances"
	if [ -z "$ids" ]; then row "no instance tagged Name=${NAME} alive" PASS "none"; else
		row "no instance tagged Name=${NAME} alive" FAIL "$ids"
		fails=$((fails + 1))
	fi

	sgs=$(sg_ids_by_name) || die "cannot list security groups"
	if [ -z "$sgs" ]; then row "security group ${SG_NAME} gone" PASS "none"; else
		row "security group ${SG_NAME} gone" FAIL "$sgs"
		fails=$((fails + 1))
	fi

	keys=$(key_ids_by_name) || die "cannot list key pairs"
	if [ -z "$keys" ]; then row "key pair ${KEY_NAME} gone" PASS "none"; else
		row "key pair ${KEY_NAME} gone" FAIL "$keys"
		fails=$((fails + 1))
	fi

	vols=$(tagged_volumes) || die "cannot list volumes"
	bad=$(printf '%s\n' "$vols" | awk 'NF && $2 != "deleting" { printf "%s(%s) ", $1, $2 }')
	if [ -z "$bad" ]; then row "no volume tagged Name/Purpose=${PURPOSE}" PASS "none"; else
		row "no volume tagged Name/Purpose=${PURPOSE}" FAIL "$bad"
		fails=$((fails + 1))
	fi

	eips=$(aws_ ec2 describe-addresses --filters "Name=tag:Purpose,Values=${PURPOSE}" --query 'Addresses[].AllocationId' --output text | tr '\t' ' ') ||
		die "cannot list addresses"
	if [ -z "$eips" ]; then row "no Elastic IP tagged Purpose=${PURPOSE}" PASS "none"; else
		row "no Elastic IP tagged Purpose=${PURPOSE}" FAIL "$eips"
		fails=$((fails + 1))
	fi

	if [ -e "$PEM" ]; then
		row "local pem removed" FAIL "$PEM"
		fails=$((fails + 1))
	else row "local pem removed" PASS "absent"; fi

	vm_sg=$(state_get vm_sg_id)
	if [ -n "$vm_sg" ]; then
		left=$(aws_ ec2 describe-security-group-rules --filters "Name=group-id,Values=${vm_sg}" \
			--query 'SecurityGroupRules[?IsEgress==`false` && Description==`'"${RULE_DESC}"'`].SecurityGroupRuleId' --output text | tr '\t' ' ') ||
			left="unreadable"
		if [ -z "$left" ]; then row "VM rule ${RULE_DESC} revoked on ${vm_sg}" PASS "none"; else
			row "VM rule ${RULE_DESC} revoked on ${vm_sg}" FAIL "$left"
			fails=$((fails + 1))
		fi
	else
		row "VM rule ${RULE_DESC} revoked" PASS "none recorded"
	fi

	line=$(newest_instance_line) || line=""
	if [ -n "$line" ] && [ "$line" != None ]; then
		IFS=$'\t' read -r id st launch _ _ _ reason <<<"$line"
		end=$(end_epoch_for "$st" "$reason")
		if [ -z "$end" ]; then end=$(date -u +%s); fi
		hrs=$(hours_between "$(epoch "$launch")" "$end")
		say ""
		say "instance-hours : ${hrs} (${id}, launch ${launch}, state ${st})"
		say "cost           : $(cost_of "$hrs") USD at ${RATE_USD_PER_H} USD/h$([ -z "$(end_epoch_for "$st" "$reason")" ] && printf ' (instance still alive: still counting)')"
	else
		launch=$(state_get launch_time)
		end=$(state_get down_time)
		if [ -n "$launch" ] && [ -n "$end" ]; then
			hrs=$(hours_between "$(epoch "$launch")" "$(epoch "$end")")
			say ""
			say "instance-hours : ${hrs} (from the state file: launch ${launch}, down ${end})"
			say "cost           : $(cost_of "$hrs") USD at ${RATE_USD_PER_H} USD/h"
		else
			say ""
			say "instance-hours : unknown (no instance visible and no usable state file)"
		fi
	fi

	say ""
	if [ "$fails" -eq 0 ]; then
		say "RESULT: PASS (nothing from this run is left)"
	else
		say "RESULT: FAIL (${fails} check(s)); run: $0 down"
		return 1
	fi
}

# ---------------------------------------------------------------- main

main() {
	local cmd=${1:-} sub=""
	[ -n "$cmd" ] || {
		usage
		exit 2
	}
	shift
	case "$cmd" in
	-h | --help | help)
		usage
		exit 0
		;;
	vm-udp-rule)
		sub=${1:-}
		if [ -n "$sub" ]; then shift; fi
		;;
	esac
	while [ $# -gt 0 ]; do
		case "$1" in
		--dry-run) DRY_RUN=1 ;;
		--show-ip) SHOW_IP=1 ;;
		--winrm) WITH_WINRM=1 ;;
		--rdp) WITH_RDP=1 ;;
		--wait-ssh) WAIT_SSH=1 ;;
		--os)
			OS_VERSION=${2:-}
			shift
			;;
		--disk-gib)
			DISK_GIB=${2:-}
			shift
			;;
		--sg-id)
			SG_ID_ARG=${2:-}
			shift
			;;
		--port)
			PORT_ARG=${2:-}
			shift
			;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "unknown argument: $1 (see --help)" ;;
		esac
		shift
	done
	case "$OS_VERSION" in 2025 | 2022) ;; *) die "--os must be 2025 or 2022" ;; esac
	printf '%s' "$DISK_GIB" | grep -Eq '^[0-9]+$' || die "--disk-gib must be a number"
	if [ "$DISK_GIB" -lt 30 ] || [ "$DISK_GIB" -gt "$MAX_DISK_GIB" ]; then
		die "--disk-gib must be between 30 and ${MAX_DISK_GIB}"
	fi

	case "$cmd" in
	plan) cmd_plan ;;
	up) cmd_up ;;
	status) cmd_status ;;
	down) cmd_down ;;
	verify-down) cmd_verify_down ;;
	vm-udp-rule) cmd_vm_udp_rule "$sub" ;;
	*)
		usage
		exit 2
		;;
	esac
}

main "$@"
