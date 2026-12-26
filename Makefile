# The latest X.Y.Z tag, with the distance from it when HEAD is past it (0.15.2 or 0.15.2-3)
VERSION ?= $(or $(firstword $(subst -g, ,$(shell git describe --tags --match '[0-9]*' 2>/dev/null))),0.0.0)

# Image variables
IMAGE_TAG ?= $(VERSION)
IMAGE_NAME ?= ghcr.io/nadavtasher/whatsapp-mcp

# The platforms of the pushed images, because the packages and the manifests run on both
IMAGE_PLATFORMS := linux/amd64,linux/arm64

# The namespace in the rendered manifests
DEPLOYMENT_NAMESPACE ?= whatsapp-mcp

# The person of a local run, whom the local gateway signs in, like the sign-in proxy does in a cluster
LOCAL_OWNER_EMAIL ?= $(shell git config user.email)

# Paths to sources
SOURCE_DIRECTORY := application

# The page and the Go module of the application image
FRONTEND_DIRECTORY := $(SOURCE_DIRECTORY)/frontend
BACKEND_DIRECTORY := $(SOURCE_DIRECTORY)/backend

# The manifest and the compose file
DEPLOYMENT_DIRECTORY := deployment

# The package tree of the deb, as it lands on the host
PACKAGING_DIRECTORY := $(DEPLOYMENT_DIRECTORY)/packaging

# The build directories of the packages
ARTIFACTS_DIRECTORY := artifacts

# The files of a release: the packages and the rendered manifests
OUTPUT_DIRECTORY := output

# The start of this make, so that each run builds the packages in a new directory
BUILD_TIME := $(shell date +%Y%m%d%H%M%S)

# The build directories of this run, one for each distribution
BUILD_DIRECTORY := $(ARTIFACTS_DIRECTORY)/$(BUILD_TIME)

# The Node image of the lock target, the same tag as the NODE_IMAGE of the Dockerfile
NODE_IMAGE := docker.io/library/node:26.15.1-alpine

# The user of make sqlc, so that the code that it writes belongs to the host user
USER_IDENTIFIER := $(shell id -u)
GROUP_IDENTIFIER := $(shell id -g)

# The compose command of the local runs
DOCKER_COMPOSE := docker compose --project-directory . -f "$(DEPLOYMENT_DIRECTORY)/docker-compose.yml"

# The compose command of the Go tests, a project of its own, so that a test run never removes the volumes of a local run
TESTS_DOCKER_COMPOSE := docker compose --project-directory . --project-name whatsapp-mcp-tests -f "$(DEPLOYMENT_DIRECTORY)/docker-compose.tests.yml"

# Export variables for usage in recipes
export VERSION IMAGE_TAG IMAGE_NAME DEPLOYMENT_NAMESPACE LOCAL_OWNER_EMAIL

# Custom variables
-include custom.mk

.PHONY: all
all: build

.PHONY: build
build: build-temporal-migration build-application

.PHONY: build-temporal-migration
build-temporal-migration:
	@docker buildx build "$(SOURCE_DIRECTORY)" --target temporal-migration --load --pull --tag "$(IMAGE_NAME)-temporal-migration:$(IMAGE_TAG)"

.PHONY: build-application
build-application:
	@docker buildx build "$(SOURCE_DIRECTORY)" --target application --load --pull --build-arg "VERSION=$(VERSION)" --tag "$(IMAGE_NAME)-application:$(IMAGE_TAG)"

.PHONY: build-backend-checker
build-backend-checker:
	@docker buildx build "$(SOURCE_DIRECTORY)" --target backend-checker --load --pull --tag "$(IMAGE_NAME)-backend-checker:$(IMAGE_TAG)"

.PHONY: build-sqlc-checker
build-sqlc-checker:
	@docker buildx build "$(SOURCE_DIRECTORY)" --target sqlc-checker --load --pull --tag "$(IMAGE_NAME)-sqlc-checker:$(IMAGE_TAG)"

.PHONY: build-frontend-checker
build-frontend-checker:
	@docker buildx build "$(SOURCE_DIRECTORY)" --target frontend-checker --load --pull --tag "$(IMAGE_NAME)-frontend-checker:$(IMAGE_TAG)"

.PHONY: push
push: push-temporal-migration push-application

# Refuse to push a dirty tree: an image must match a commit
.PHONY: clean-working-tree
clean-working-tree:
	@test -z "$$(git status --porcelain)" || (echo "There are uncommitted changes in the repository, refusing push" && false)

# Builds and pushes one image for all platforms, because docker cannot load an image of more than one platform
push-%: clean-working-tree
	@docker buildx build "$(SOURCE_DIRECTORY)" --target "$*" --platform "$(IMAGE_PLATFORMS)" --push --pull --build-arg "VERSION=$(VERSION)" --tag "$(IMAGE_NAME)-$*:$(IMAGE_TAG)"

# The package-lock.json of the page, with the npm of the Node image
.PHONY: lock
lock:
	@docker run --rm -v "$(abspath $(FRONTEND_DIRECTORY))":/frontend -w /frontend "$(NODE_IMAGE)" npm install --package-lock-only

# The code of the package database from the queries and the schema
.PHONY: sqlc
sqlc: build-sqlc-checker
	@docker run --rm --user "$(USER_IDENTIFIER):$(GROUP_IDENTIFIER)" --volume "$(abspath $(BACKEND_DIRECTORY)):/backend" "$(IMAGE_NAME)-sqlc-checker:$(IMAGE_TAG)" generate

# One target for each tool, CI runs each one as its own job
.PHONY: check
check: check-golangci-lint check-go-test check-sqlc check-eslint check-typescript

.PHONY: check-golangci-lint
check-golangci-lint: build-backend-checker
	@docker run --rm "$(IMAGE_NAME)-backend-checker:$(IMAGE_TAG)" golangci-lint run ./...

# The tests make their databases in a Postgres of their own, which stays after a failure
.PHONY: check-go-test
check-go-test: build-backend-checker
	@$(TESTS_DOCKER_COMPOSE) down --volumes
	@$(TESTS_DOCKER_COMPOSE) run --rm backend-tests
	@$(TESTS_DOCKER_COMPOSE) down --volumes

# Fails when the committed code of sqlc does not match the queries and the schema
.PHONY: check-sqlc
check-sqlc: build-sqlc-checker
	@docker run --rm "$(IMAGE_NAME)-sqlc-checker:$(IMAGE_TAG)" diff

.PHONY: check-eslint
check-eslint: build-frontend-checker
	@docker run --rm "$(IMAGE_NAME)-frontend-checker:$(IMAGE_TAG)" npm run lint:ci

.PHONY: check-typescript
check-typescript: build-frontend-checker
	@docker run --rm "$(IMAGE_NAME)-frontend-checker:$(IMAGE_TAG)" npm run typecheck

# The whole instance on this host. Each Job of the compose file runs before the services that need it
.PHONY: run
run: build
	@$(DOCKER_COMPOSE) up application-postgres temporal-postgres temporal application worker gateway

# One full manifest for each sign-in proxy, which the user fills with jinjasubst
.PHONY: render
render: render-basic-auth render-oauth2-proxy

.PHONY: render-basic-auth
render-basic-auth:
	@mkdir -p "$(OUTPUT_DIRECTORY)"
	@SIGN_IN=basic-auth jinjasubst -e -s -o "$(OUTPUT_DIRECTORY)/kubernetes-whatsapp-mcp-basic-auth-$(VERSION)-template.yml" < "$(DEPLOYMENT_DIRECTORY)/kubernetes.yml"

.PHONY: render-oauth2-proxy
render-oauth2-proxy:
	@mkdir -p "$(OUTPUT_DIRECTORY)"
	@SIGN_IN=oauth2-proxy jinjasubst -e -s -o "$(OUTPUT_DIRECTORY)/kubernetes-whatsapp-mcp-oauth2-proxy-$(VERSION)-template.yml" < "$(DEPLOYMENT_DIRECTORY)/kubernetes.yml"

# One package for each distribution, because the names of the Docker packages differ
.PHONY: packages
packages: package-deb-debian package-deb-ubuntu

.PHONY: package-deb-debian
package-deb-debian: $(OUTPUT_DIRECTORY)/whatsapp-mcp_$(VERSION)_debian_all.deb

.PHONY: package-deb-ubuntu
package-deb-ubuntu: $(OUTPUT_DIRECTORY)/whatsapp-mcp_$(VERSION)_ubuntu_all.deb

# The build directory of one distribution: a copy of the package tree, with each file rendered. The distribution picks the Depends line.
# FORCE makes it again when the package exists, because the tree can change.
.PHONY: FORCE
render-package-%: FORCE
	@mkdir -p "$(BUILD_DIRECTORY)"
	@cp -r "$(PACKAGING_DIRECTORY)" "$(BUILD_DIRECTORY)/$*"
	@find "$(BUILD_DIRECTORY)/$*" -type f -print0 | DISTRIBUTION="$*" xargs -0 -I{} jinjasubst -e -s -i {} -o {}

# Git keeps no empty directory and no file mode other than the executable bit, so the recipe makes the users directory and sets the modes
$(OUTPUT_DIRECTORY)/whatsapp-mcp_$(VERSION)_%_all.deb: render-package-%
	@mkdir -p "$(@D)"
	@mkdir -p "$(BUILD_DIRECTORY)/$*/etc/whatsapp-mcp/users"
	@chmod -R u=rwX,go=rX "$(BUILD_DIRECTORY)/$*"
	@chmod 600 "$(BUILD_DIRECTORY)/$*/etc/whatsapp-mcp/environment"
	@chmod 700 "$(BUILD_DIRECTORY)/$*/etc/whatsapp-mcp/users"
	@dpkg-deb --root-owner-group -Zxz --build "$(BUILD_DIRECTORY)/$*" "$@"

.PHONY: clean
clean:
	@$(DOCKER_COMPOSE) down --volumes --remove-orphans
	@rm -rf "$(ARTIFACTS_DIRECTORY)" "$(OUTPUT_DIRECTORY)"
