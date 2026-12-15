# ==================================================================================== #
# HELPERS
# ==================================================================================== #

## help: print this help message
.PHONY: help
help:
	@echo 'Usage:'
	@sed -n 's/^##//p' ${MAKEFILE_LIST} | column -t -s ':' |  sed -e 's/^/ /'

## licenses-report: generate a report of all licenses
.PHONY: licenses-report
licenses-report:
ifeq ($(SKIP_LICENSES_REPORT), true)
	@echo "Skipping licenses report"
	rm -rf ./licenses && mkdir -p ./licenses
else
	@echo "Generating licenses report"
	rm -rf ./licenses
	go run github.com/google/go-licenses@v1.6.0 save . --save_path ./licenses
	go run github.com/google/go-licenses@v1.6.0 report . > ./licenses/THIRD-PARTY.csv
	cp LICENSE ./licenses/LICENSE.txt
endif

# ==================================================================================== #
# QUALITY CONTROL
# ==================================================================================== #

## tidy: format code and tidy modfile
.PHONY: tidy
tidy:
	go fmt ./...
	go mod tidy -v

## audit: run quality control checks - in CI the e2e tests run separately (see e2e-test)
.PHONY: audit
audit:
	gofmt -l .
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@latest -checks=all,-SA1019,-ST1000,-U1000,-ST1003 ./...
ifeq ($(CI), true)
	go test -timeout 45m -race -vet=off -coverprofile=coverage.out $(shell go list ./... | grep -v '/e2e$$')
else
	go test -timeout 45m -race -vet=off -coverprofile=coverage.out ./...
endif
	go mod verify

## e2e-test: run the e2e tests. In CI, E2E_RUNTIMES names the one suite to run (a TestWithMinikube* test
## function, see e2e_runtimes in .github/workflows/ci.yml), so they run in parallel jobs, each keeping its
## own coverage file. -v prints how long each test case takes.
.PHONY: e2e-test
e2e-test:
ifdef E2E_RUNTIMES
	go test -timeout 45m -race -vet=off -v -run '^$(E2E_RUNTIMES)$$' ./e2e/...
	mv e2e/e2e-coverage-containerd.out e2e/e2e-coverage-$(E2E_RUNTIMES).out
else
	go test -timeout 45m -race -vet=off -v ./e2e/...
endif

## charttesting: Run Helm chart unit tests
.PHONY: charttesting
charttesting:
	@set -e; \
	for dir in charts/steadybit-extension-*; do \
		echo "Unit Testing $$dir"; \
		helm unittest $$dir; \
	done

## chartlint: Lint charts
.PHONY: chartlint
chartlint:
	ct lint --config chartTesting.yaml

## chart-bump-version: Bump the patch version and optionally set the appVersion
.PHONY: chart-bump-version
chart-bump-version:
	@set -e; \
	for dir in charts/steadybit-extension-*; do \
		if [ ! -z "$(APP_VERSION)" ]; then \
					yq -i ".appVersion = strenv(APP_VERSION)" $$dir/Chart.yaml; \
		fi; \
		CHART_VERSION=$$(semver -i patch $$(yq '.version' $$dir/Chart.yaml)) \
		yq -i ".version = strenv(CHART_VERSION)" $$dir/Chart.yaml; \
		grep -e "^version:" -e "^appVersion:" $$dir/Chart.yaml; \
	done
# ==================================================================================== #
# BUILD
# ==================================================================================== #

## build: build the extension
.PHONY: build
build:
	go mod verify
	go build -o=./extension

## run: run the extension
.PHONY: run
run: tidy build
	./extension

## container: build the container image
.PHONY: container
container:
	docker build --build-arg ADDITIONAL_BUILD_PARAMS="-cover -covermode=atomic" --build-arg SKIP_LICENSES_REPORT="true" --build-arg SKIP_LICENSES_REPORT="true" -t extension-kubernetes:latest .
