FROM ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
ENV RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie
# Suppress service starts in an image build. This does not mock file/user setup.
RUN printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d && chmod 0755 /usr/sbin/policy-rc.d
WORKDIR /repo
# Copy only public bootstrap inputs, never the deployment .env or TLS keys.
COPY backend/deploy/aws/bootstrap /repo/backend/deploy/aws/bootstrap
COPY backend/deploy/host /repo/backend/deploy/host
COPY backend/deploy/systemd /repo/backend/deploy/systemd
COPY backend/deploy/meta-deploy.sh /repo/backend/deploy/meta-deploy.sh
COPY backend/deploy/tls/make-self-signed.sh /repo/backend/deploy/tls/make-self-signed.sh
RUN bash backend/deploy/aws/bootstrap/test/run-dry-run.sh
CMD ["bash", "backend/deploy/aws/bootstrap/bootstrap.sh", "--dry-run"]
