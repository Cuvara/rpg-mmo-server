FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive RPG_BOOTSTRAP_REHEARSAL=1
# Suppress service starts in an image build. This does not mock file/user setup.
RUN printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d && chmod 0755 /usr/sbin/policy-rc.d
WORKDIR /repo
# Copy only public bootstrap inputs, never the deployment .env or TLS keys.
COPY backend/deploy/aws/bootstrap /repo/backend/deploy/aws/bootstrap
COPY backend/deploy/host /repo/backend/deploy/host
COPY backend/deploy/systemd /repo/backend/deploy/systemd
COPY backend/deploy/meta-deploy.sh /repo/backend/deploy/meta-deploy.sh
COPY backend/deploy/tls/make-self-signed.sh /repo/backend/deploy/tls/make-self-signed.sh
# Tenant backup code closure for the tenant-backup phase. Copy the scripts by
# name so no tenant state or local env file in the checkout reaches the image.
COPY backend/deploy/tenant/backup-tenants.sh backend/deploy/tenant/lib.sh backend/deploy/tenant/secrets.sh /repo/backend/deploy/tenant/
COPY backend/deploy/db/backup.sh backend/deploy/db/redis-backup.sh backend/deploy/db/offsite-backup.sh /repo/backend/deploy/db/
COPY backend/deploy/monitoring/notify.sh /repo/backend/deploy/monitoring/notify.sh
# The public template (no values) that tenant/secrets.sh reads for its key list.
COPY backend/deploy/.env.example /repo/backend/deploy/.env.example
RUN bash backend/deploy/aws/bootstrap/test/run-dry-run.sh
CMD ["bash", "backend/deploy/aws/bootstrap/bootstrap.sh", "--dry-run"]
