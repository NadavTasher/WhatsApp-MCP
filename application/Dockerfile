# syntax=docker.io/docker/dockerfile:1.17

# Node 26, the current LTS, the same tag as the lock target of the Makefile
ARG NODE_IMAGE=docker.io/library/node:26.15.1-alpine

# Go 1.27, the version of go.mod, on Debian trixie like the final image
ARG GOLANG_IMAGE=docker.io/library/golang:1.27.5-trixie

# golangci-lint 2.16, with its own Go, for make check-golangci-lint
ARG GOLANGCI_LINT_IMAGE=docker.io/golangci/golangci-lint:v2.16.0

# sqlc 1.31, for make check-sqlc and make sqlc
ARG SQLC_IMAGE=docker.io/sqlc/sqlc:1.31.1

# Debian 13 for the final image
ARG DEBIAN_IMAGE=docker.io/library/debian:13

# Temporal 1.32, the same version as the server image in the manifest and in compose, for the schema files and the CLI
ARG ADMIN_TOOLS_IMAGE=docker.io/temporalio/admin-tools:1.32.2

# The Temporal steps of the migration Jobs, as in the setup scripts of the Temporal docs
FROM ${ADMIN_TOOLS_IMAGE} AS temporal-migration

# Makes the databases temporal and temporal_visibility and applies the schema versions that they do not have, and each step does
# nothing when its work is done. temporal-sql-tool reads the password from SQL_PASSWORD, never from the command line.
COPY --chmod=755 <<'EOF' /usr/local/bin/migrate-temporal-schema
#!/bin/sh
set -eu

# The history of the workflows
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal create
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal setup-schema -v 0.0
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal update-schema -d /etc/temporal/schema/postgresql/v12/temporal/versioned

# The visibility, which lists the workflows, with the same steps and its own schema files
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal_visibility create
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal_visibility setup-schema -v 0.0
temporal-sql-tool --plugin postgres12 --ep "$POSTGRES_SEEDS" -p 5432 -u "$POSTGRES_USER" --db temporal_visibility update-schema -d /etc/temporal/schema/postgresql/v12/visibility/versioned
EOF

# Makes the namespace default, which the web process and the worker use, if it is missing. The history of a closed send stays for 7 days.
COPY --chmod=755 <<'EOF' /usr/local/bin/create-temporal-namespace
#!/bin/sh
set -eu
if ! temporal operator namespace describe --address "$TEMPORAL_ADDRESS" -n default; then
  temporal operator namespace create --address "$TEMPORAL_ADDRESS" -n default --retention 168h
fi
EOF

# Waits until the Temporal server answers, for the init container of the namespace Job
COPY --chmod=755 <<'EOF' /usr/local/bin/wait-for-temporal
#!/bin/sh
set -eu
until temporal operator cluster health --address "$TEMPORAL_ADDRESS"; do
  sleep 1
done
EOF

# The npm dependencies of the Mantine page, on the platform of the build host, because the page is the same on each platform
FROM --platform=${BUILDPLATFORM} ${NODE_IMAGE} AS frontend-dependencies

# The working directory of the page
WORKDIR /frontend

# The lockfile first, so a source change does not install the dependencies again
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci

# The sources of the page with all dependencies, for the build and the checks
FROM frontend-dependencies AS frontend-checker

# The sources of the page
COPY frontend ./

# The static files of the page, in /frontend/dist
FROM frontend-checker AS frontend-builder

# Build the page
RUN npm run build

# The Go modules of the backend, before the sources for caching. Go compiles for each platform on the platform of the build host
FROM --platform=${BUILDPLATFORM} ${GOLANG_IMAGE} AS backend-dependencies

# The working directory of the module
WORKDIR /backend

# The module files first, so a source change does not download the modules again
COPY backend/go.mod backend/go.sum ./
RUN go mod download

# The program of the backend, static, so that the final image needs no Go
FROM backend-dependencies AS backend-builder

# The sources of the backend
COPY backend ./

# The platform of the image, which buildx sets
ARG TARGETOS TARGETARCH

# One binary for all commands
RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -o /whatsapp-mcp ./src

# The lint and the tests of the backend, run by make check
FROM ${GOLANGCI_LINT_IMAGE} AS backend-checker

# The working directory of the module
WORKDIR /backend

# The modules, then the sources and the settings of the linters
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend ./

# The code that sqlc makes, which make check-sqlc compares with the queries and the schema
FROM ${SQLC_IMAGE} AS sqlc-checker

# The queries, the schema and the settings of sqlc
COPY backend /backend

# sqlc reads sqlc.yaml from the working directory
WORKDIR /backend

# The program of the backend, whose command picks the server, the worker or a task
FROM ${DEBIAN_IMAGE} AS application

# Non-interactive installs
ENV DEBIAN_FRONTEND=noninteractive

# The certificates of WhatsApp and of the TLS hosts that the worker calls
RUN apt update && \
    apt -y install --no-install-recommends ca-certificates && \
    rm -r /var/lib/apt/lists

# curl, the compose healthcheck calls the health route with it
RUN apt update && \
    apt -y install --no-install-recommends curl && \
    rm -r /var/lib/apt/lists

# The program
COPY --from=backend-builder /whatsapp-mcp /usr/local/bin/whatsapp-mcp

# The goose migrations, which migrate runs
COPY backend/migrations /migrations

# The build of the page
COPY --from=frontend-builder /frontend/dist /static

# Where the page and the migrations are
ENV STATIC_DIRECTORY=/static MIGRATIONS_DIRECTORY=/migrations

# The version from the Makefile, which the test message shows
ARG VERSION
ENV VERSION=${VERSION}

# The web process. The manifest runs the worker and the migration with their own command
CMD ["whatsapp-mcp", "server"]
