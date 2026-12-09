DAEMONS = authd routd runed onbod dashd proxyd webd teled discd emaid slakd gitd googd ttsd
# COMPONENTS are sibling pieces with their own Makefile and README. They live
# in this monorepo but are orthogonal: their code does not import
# arizuko-internal packages. egress is what runed starts per spawn (egress/README.md).
COMPONENTS = egress anteval

# DOCKER may be overridden by the caller for hosts where the invoking user is
# in the docker group (then `make images DOCKER=docker`). Default is
# `sudo docker` so `make images` works consistently across dev hosts.
DOCKER ?= sudo docker
# The store server image arizuko speaks to; `make images` tags it `extenddb`
# for the host's ExtendDB service.
EXTENDDB_IMAGE ?= ghcr.io/extenddb/extenddb-postgres:0.1.13
# sudo strips env; inject DOCKER_BUILDKIT via `env` after the sudo prefix.
# If DOCKER is overridden to plain `docker`, the env prefix is still harmless.
DOCKER_SUDO = $(filter sudo,$(DOCKER))
DOCKER_BIN  = $(filter-out sudo,$(DOCKER))
DOCKER_BUILD = $(DOCKER_SUDO) env DOCKER_BUILDKIT=1 $(DOCKER_BIN) build

build:
	go build -o arizuko ./cmd/arizuko/
	@# `foreach ... ;` expands to one recipe LINE whose exit status is the LAST
	@# command's, so a daemon that fails is masked by any later success. Measured
	@# 2026-10-09: `make build` returned 0 after dashd failed on a read-only Go
	@# cache, which makes every "build is green" claim worthless (BUGS
	@# `BUILD-DAEMON-FAILURE-MASKED`). A shell loop with `|| exit` stops at the
	@# first failure and names it.
	@set -e; for d in $(DAEMONS) $(COMPONENTS); do \
	  $(MAKE) -C $$d build || { echo "build: $$d failed" >&2; exit 1; }; \
	done

# kernel: the guest kernel arizuko boots per turn (spec 8/41). Its own target and
# NOT a stage of ant/Dockerfile: ant/ took 130 commits in 60 days while this
# changes only when KVER or the fragment does, and `docker builder prune -f` —
# the disk lever the spec names — deletes a build cache, so a kernel living in
# one would be thrown away by the documented cleanup.
#
# The artifact key is the version plus a hash of EVERY input that lands in the
# artifact — the fragment and guest-init's sources. guest-init belongs in the key
# because it ships inside initrd.gz, and the Dockerfile because it decides what the
# artifact contains. Both were learned the same way on 2026-09-24: with the
# fragment alone an init fix left the key unchanged, and with the fragment plus
# guest-init a Dockerfile fix to the initrd's device nodes left it unchanged too.
# Each time the target short-circuited on the existing bzImage and shipped stale.
# EVERY input to the artifact belongs in the key. `make images` depends on this path; it never
# produces it. KERNEL_DIR lands under the instance data dir, which is root-owned,
# so the mkdir carries the same $(DOCKER_SUDO) prefix docker already needs.
KVER ?= 6.1.112
# The key hashes every input that changes the ARTIFACT, and _test.go is not one:
# it does not enter the initrd, and hashing it made a test-only edit trigger a
# 30-60 minute kernel rebuild. It earlier missed guest-init and then the
# Dockerfile, and both times shipped a stale bzImage — so the rule is every input
# the artifact has, and nothing that is not one.
KERNEL_KEY = $(KVER)-$(shell cat kernel/Dockerfile kernel/arizuko.fragment kernel/check-config.sh \
  $(filter-out %_test.go,$(wildcard kernel/guest-init/*.go)) | sha256sum | cut -c1-12)
KERNEL_DIR ?= $(DATA_DIR)/images/kernel-$(KERNEL_KEY)
# Both targets make the stage 755: `mktemp -d` makes it 700, and with `sudo`
# it belongs to root, so the checks that run as the caller cannot enter it.

kernel:
	@set -eu; \
	  if [ -z "$(DATA_DIR)" ]; then echo "kernel: set DATA_DIR=<instance data dir>" >&2; exit 1; fi; \
	  if [ -e "$(KERNEL_DIR)" ] || [ -L "$(KERNEL_DIR)" ]; then \
	    if [ -s "$(KERNEL_DIR)/bzImage" ] && [ -s "$(KERNEL_DIR)/initrd.gz" ] && \
	      [ -s "$(KERNEL_DIR)/kernel.config" ] && gzip -t "$(KERNEL_DIR)/initrd.gz"; then \
	      echo "kernel: $(KERNEL_DIR) is current for $(KERNEL_KEY)"; exit 0; fi; \
	    echo "kernel: $(KERNEL_DIR) is incomplete; keep it for inspection" >&2; exit 1; fi; \
	  $(DOCKER_BUILD) --target out -t arizuko-kernel:$(KERNEL_KEY) \
	    --build-arg KVER=$(KVER) kernel/; \
	  $(DOCKER_SUDO) mkdir -p "$(dir $(KERNEL_DIR))"; \
	  stage=$$($(DOCKER_SUDO) mktemp -d "$(dir $(KERNEL_DIR)).kernel-partial.XXXXXX"); \
	  $(DOCKER_SUDO) chmod 755 "$$stage"; \
	  echo "kernel: exporting to $$stage"; \
	  $(DOCKER) run --rm -v "$$stage:/dst" arizuko-kernel:$(KERNEL_KEY) \
	    sh -c 'cp /out/bzImage /out/initrd.gz /out/kernel.config /dst/'; \
	  if ! { test -s "$$stage/bzImage" && test -s "$$stage/kernel.config" && \
	    test -s "$$stage/initrd.gz" && gzip -t "$$stage/initrd.gz"; }; then \
	    echo "kernel: incomplete export at $$stage" >&2; exit 1; fi; \
	  if [ -e "$(KERNEL_DIR)" ] || [ -L "$(KERNEL_DIR)" ]; then \
	    echo "kernel: $(KERNEL_DIR) appeared during export; $$stage kept" >&2; exit 1; fi; \
	  $(DOCKER_SUDO) mv -T "$$stage" "$(KERNEL_DIR)"; \
	  echo "kernel: $(KERNEL_DIR)"
.PHONY: kernel

OUT ?= .
DOCKER_TARGETS = $(addprefix docker-build-,arizuko egress $(DAEMONS))

docker-build: $(DOCKER_TARGETS)

docker-build-arizuko:
	CGO_ENABLED=1 go build -o $(OUT)/arizuko ./cmd/arizuko/

# egress is a COMPONENT, not a daemon, and it is in the image anyway: under the
# QEMU substrate runed starts it as a HOST process on the tap's host side, not
# as a container from EGRESS_IMAGE (spec 8/41 §"The runed deploy topology").
docker-build-egress:
	CGO_ENABLED=0 go build -o $(OUT)/egress ./egress/cmd/egress/

$(addprefix docker-build-,$(DAEMONS)): docker-build-%:
	$(MAKE) -C $* OUT=$(OUT) build

.PHONY: docker-build docker-build-arizuko docker-build-egress $(DOCKER_TARGETS)

# lint is the ONE gate, and CI runs exactly this target. Four checks, in the
# order that fails cheapest first:
#
#   gofmt   — formatting drifted silently for want of a gate, and a dirty file
#             makes every later diff noisier than the change it carries.
#   go vet  — one module, so `./...` from here covers every daemon and
#             component; no sub-make repeats it over a subset.
#   golangci-lint — the swallow-class gate (errcheck + nilerr, .golangci.yml).
#             Skipped with a notice when not installed, so the gate degrades to
#             a warning on a machine without it instead of blocking the commit.
#   doc tests — webdocs, specrefs and bugsindex need no docker and pin the
#             docs, so a doc edit fails here before it reaches a reviewer.
lint:
	@out=$$(gofmt -l $(GOFMT_DIRS)); \
	  if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...
	# guest-init is its own module, so the root ./... cannot vet it (see `test`).
	cd kernel/guest-init && go vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then \
	  golangci-lint run; \
	else \
	  echo "note: golangci-lint absent, the errcheck/nilerr gate did not run"; \
	fi
	go test ./tests/webdocs ./tests/specrefs ./tests/bugsindex -count=1
	@# A Markdown doc states its fact and never links a spec. Allowed: the
	@# reading-order row of README.md and tests/README.md, which describes specrefs.
	@out=$$(git grep -nE 'specs/|spec [0-9]+/[0-9A-Z]' -- README.md ARCHITECTURE.md INSTALL.md \
	  SECURITY.md ROUTING.md EXTENDING.md GRANTS.md '*/README.md' ':!ant/skills/**' \
	  ':!third_party/**' ':!specs/**' ':!tests/README.md' | grep -v '^README.md:[0-9]*:.*\[`specs/index.md`\]'); \
	  if [ -n "$$out" ]; then echo "lint: a Markdown doc links a spec:"; echo "$$out"; exit 1; fi

# docs-nav writes the sidebar declared in template/web/nav.json into every page
# of the operator site; `lint` fails on a page whose copy differs.
docs-nav:
	go test ./tests/webdocs -run TestWebDocsNavIsGenerated -count=1 -write-nav
.PHONY: docs-nav

# The tree's own Go, excluding vendored and scratch checkouts.
GOFMT_DIRS = $(shell git ls-files '*.go' | grep -v '^third_party/' | xargs -r dirname | sort -u)

# A package that hits go test's built-in 10m timeout dies with a goroutine dump
# and NO `--- FAIL:` line — only a bare `FAIL <pkg> 600s`, which reads as a flaky
# assertion. BUGS F37 hunted that signature as a slakd race for six weeks; the
# package was outrunning a budget nobody had chosen. This names the budget for
# every invocation that names none. `+=` keeps a caller's own GOFLAGS, and an
# inline `-timeout` on a recipe below still wins, because go's command line beats
# GOFLAGS: integration, test-race and test-e2e keep the budgets they name
# (BUGS L26).
export GOFLAGS += -timeout=20m

# Every test that touches a store runs against a store server, so the suite needs
# docker: dyntest starts one per test binary and removes it at the end.
# ARIZUKO_TEST_DYNAMO_ENDPOINT points the same suites at one that is already
# running — the PostgreSQL deployment, or Amazon's own service.
# -timeout is explicit because the DEFAULT is 10m per package and two packages need
# more than that: measured 2026-10-07, routd 601s and store 601s both died on the
# default, so `make test` - the documented dev loop - could not pass on this host.
# A gate that always fails teaches people to ignore it (BUGS `L398`). The number is
# a ceiling for a hang, not a budget: the slowness itself is the finding.
# lint-helm renders the kubernetes chart. It needs no cluster: `lint` and `template`
# are template evaluation, and template evaluation is where this chart failed — it
# rendered a Deployment for `gated`, deleted at v0.50.0, and no routd, runed or authd,
# so `helm install` built a cluster with no router and no execution plane (BUGS `S1b`).
#
# The fixture is required because every must-set value is `required` with no default: a
# bare lint fails ON PURPOSE, naming the first key an operator has to set. `ci/` is
# chart-testing's convention for exactly this.
#
# A missing helm prints a notice instead of failing, the same shape `lint` takes for
# golangci-lint: a machine without it still gets the Go gate.
HELM ?= helm
lint-helm:
	@if ! command -v $(HELM) >/dev/null 2>&1; then \
	  echo "lint-helm: no $(HELM) on PATH — skipping (CI installs it)"; exit 0; fi
	$(HELM) lint deploy/helm/arizuko -f deploy/helm/arizuko/ci/lint-values.yaml
	$(HELM) template ci deploy/helm/arizuko -f deploy/helm/arizuko/ci/lint-values.yaml > ./tmp/helm-render.yaml
	@# The daemon that must not come back, and the three that must be there.
	@if grep -q gated ./tmp/helm-render.yaml; then \
	  echo "lint-helm: the render names 'gated', deleted at v0.50.0 (BUGS S1b)" >&2; exit 1; fi
	@for d in routd runed authd; do \
	  grep -q "component: $$d" ./tmp/helm-render.yaml || \
	    { echo "lint-helm: the render has no $$d; a cluster without it has no $$d" >&2; exit 1; }; \
	done
	@echo "lint-helm: renders $$(grep -c 'kind: Deployment' ./tmp/helm-render.yaml) deployments, no gated"

test:
	go test ./... -count=1 -short -timeout 1800s
	# guest-init is its OWN module (kernel/guest-init/go.mod), so the root ./...
	# cannot see it — measured: `go list ./... | grep -c guest-init` is 0. Its
	# tests would have been written and then never run by anything. The module is
	# separate on purpose: it is PID 1 in an initrd holding one binary and it
	# takes no dependency it can avoid, so it carries no go.sum.
	cd kernel/guest-init && go test ./... -count=1 -short
	bash tests/artifact_cache_test.sh
	bash kernel/check-config_test.sh

# integration: pure integration tests in tests/ (no -short; hits real DBs,
# real HTTP between daemons). Excluded from `make test` due to setup cost.
#
# CI does NOT run this. It runs lint, test and test-e2e
# (.github/workflows/ci.yml); wiring this target in is a cost call.
integration:
	# 600s, not 120s: tests/ holds the container-turn cases and their own
	# turnTimeout is 4 minutes, so a 120s package budget killed the binary
	# before any test could report — the F37 signature above, a bare
	# `FAIL <pkg> 124s` with no `--- FAIL:` line.
	go test ./tests/... -count=1 -timeout 600s
	go test ./objstore/dynstore/... -count=1 -timeout 300s
	go test ./tests/dynamo/... -count=1 -timeout 300s
.PHONY: integration

# test-all: full suite — unit + integration + Playwright. What CI runs on
# a release candidate. Equivalent to: test + integration + play.
test-all: test integration play
.PHONY: test-all

# test-race: race detector on concurrency-critical packages only.
# ~10x slower than make test; run before tagging.
#
# -timeout 30m because two packages exceed go's 10m per-package default under
# -race and the target died on the panic instead of finishing, so the gate the
# release procedure names could never run (BUGS L26). Measured 2026-08-29 on
# this tree: store 856s, routd 612s, 0 races in either.
#
# objstore joined 2026-09-22: it is the storage layer every daemon writes
# through — GuardedBatch and the conformance interleaves — and it was outside
# the list. It costs 13s of the ~25 minutes, measured: objstore 1.0s, dynstore
# 11.0s, dyntest 1.0s, 0 races. The list stays bounded by COST, not derived,
# because -race over the whole tree is not a gate anyone would run.
test-race:
	go test -race -count=1 -timeout 30m ./runed/... ./routd/... ./store/... ./authd/... ./objstore/...
.PHONY: test-race

# test-e2e: release-only webd route-token E2E tests (TestE2E*, slow, ≤5 min).
# Run before tagging. `go test` exits 0 even when -run matches nothing, so
# fail explicitly on "no tests to run" — a selector matching zero tests must
# not pass as a green gate.
test-e2e:
	@out=$$(go test ./webd/... -count=1 -run E2E -timeout 300s 2>&1); code=$$?; \
	printf '%s\n' "$$out"; \
	if printf '%s' "$$out" | grep -q 'no tests to run'; then \
		echo "test-e2e: -run E2E matched no tests in ./webd/... — gate would pass vacuously" >&2; \
		exit 1; \
	fi; \
	exit $$code
.PHONY: test-e2e


# play: Playwright browser suite against a throwaway dashd + seeded sqlite.
# Builds seed + dashd binaries on demand. Requires Node + one-time
# `npx playwright install --with-deps chromium` under tests/dashd-playwright/.
play:
	cd tests/dashd-playwright && npx playwright test
.PHONY: play

# test-dash: alias for play (backward compat).
test-dash: play
.PHONY: test-dash

# smoke: post-deploy liveness of a running instance — every container healthy
# (adapters degraded by a down platform link warn, not fail) + egress isolation.
# This is the FREE tier of tests/integration_features_smoke_test.go (no model
# credits); the credit-spending end-to-end tier there is opt-in. Single source:
# the smoke logic lives in one place, run here and by `go test` directly.
# Run after every redeploy: `make smoke SMOKE_INSTANCE=krons`.
SMOKE_INSTANCE ?= krons
smoke:
	SMOKE_INSTANCE=$(SMOKE_INSTANCE) SMOKE_DOCKER='$(DOCKER)' \
	  go test ./tests/ -tags smoke -count=1 -v \
	  -run 'TestSmoke_ContainerHealth|TestSmoke_EgressImage'
.PHONY: smoke

clean:
	rm -f arizuko
	rm -rf tmp/
	@# A clean that stops at the first failure leaves the rest dirty, so this one
	@# keeps going and reports at the end — the opposite trade from `build`, and
	@# deliberate: a half-clean tree is worse than a loud one.
	@rc=0; for d in $(DAEMONS) $(COMPONENTS); do \
	  $(MAKE) -C $$d clean || rc=1; \
	done; exit $$rc

# The Dockerfile copies ant/skills from the build context, and .dockerignore
# cannot follow .gitignore. An ignored or untracked skill directory has no
# SKILL.md, lands in /opt/arizuko, and routd's start-time core install exits on
# it, so every instance restart-loops. The runtime image has no git to filter.
check-skills:
	@leftovers=$$(git status --porcelain --ignored -- ant/skills ant/hooks ant/.claude packages | grep -E "^(!!|\?\?)"); \
	if [ -n "$$leftovers" ]; then \
	  echo "check-skills: untracked or ignored paths under ant/skills, ant/hooks, ant/.claude or packages would ship in the image:" >&2; \
	  echo "$$leftovers" >&2; exit 1; fi

images: check-skills
	# Retain image IDs that an idle gVisor runtime can still launch.
	# Bound the BUILD cache. A full rebuild
	# leaves 15-22GB of BuildKit cache that nothing ever collects, so the third
	# rebuild on a busy host dies at 99% disk — twice on 2026-08-18, twice more
	# on 2026-08-20. --keep-storage caps it WITHOUT going cold: an unbounded
	# `builder prune -f` would reclaim the same space and then make every
	# subsequent build recompile every layer.
	$(DOCKER) builder prune -f --keep-storage 8GB
	$(DOCKER_BUILD) -t arizuko .
	$(DOCKER_BUILD) -t arizuko-whatsapp -f whapd/Dockerfile .
	$(DOCKER_BUILD) -t arizuko-egress -f egress/Dockerfile .
	$(DOCKER_BUILD) -t arizuko-davd -f davd/Dockerfile .
	$(DOCKER_BUILD) -t arizuko-ttsd -f ttsd/Dockerfile .
	$(DOCKER_BUILD) -t whisper sidecar/whisper
	$(DOCKER) pull $(EXTENDDB_IMAGE)
	$(DOCKER) tag $(EXTENDDB_IMAGE) extenddb
	make -C ant image DOCKER="$(DOCKER)"
	make rootfs

# Keep the agent image tag: another instance on this Docker host can select gVisor.
# rootfs exports the agent image's filesystem as a directory tree, which is what
# the QEMU substrate boots read-only per turn (spec 8/41 §"The image and the guest
# kernel"). `docker export` of a created-but-never-started container gives the flat
# filesystem; `docker save` gives layers, which the guest cannot mount, and
# virtio-fs exports a directory, so the tree cannot stay a tarball.
#
# It is keyed on the IMAGE ID, not a tag, for the reason the kernel key hashes its
# inputs: `arizuko-ant:latest` moves under you, and a guest booting last week's
# rootfs against this week's ant is the failure that has no error message.
#
# MEASURED: the tree is ~7 GB (7.2 GB on krons, 2026-10-21), against a host that has had 3.5 GB free. There is
# deliberately NO free-space check here — the operator's lever is `docker builder
# prune -f`, and a guard would refuse a build that the lever makes fit.
ROOTFS_KEY = $(shell $(DOCKER) image inspect --format '{{.Id}}' arizuko-ant:latest 2>/dev/null | cut -d: -f2 | cut -c1-12)
ROOTFS_DIR ?= $(DATA_DIR)/images/rootfs-$(ROOTFS_KEY)

rootfs:
	@set -eu; \
	  if [ -z "$(DATA_DIR)" ]; then echo "rootfs: set DATA_DIR=<instance data dir>" >&2; exit 1; fi; \
	  if [ -z "$(ROOTFS_KEY)" ]; then echo "rootfs: no arizuko-ant:latest image — run \`make agent\` first" >&2; exit 1; fi; \
	  image_id=$$($(DOCKER) image inspect --format '{{.Id}}' arizuko-ant:latest); \
	  case "$$image_id" in sha256:$(ROOTFS_KEY)*) ;; *) \
	    echo "rootfs: arizuko-ant:latest moved after the cache key was selected" >&2; exit 1;; esac; \
	  image_env=$$($(DOCKER) image inspect --format '{{json .Config.Env}}' "$$image_id"); \
	  if [ -z "$$image_env" ] || [ "$$image_env" = null ] || [ "$$image_env" = '[]' ]; then \
	    echo "rootfs: image has no environment metadata" >&2; exit 1; fi; \
	  if [ -e "$(ROOTFS_DIR)" ] || [ -L "$(ROOTFS_DIR)" ]; then \
	    if [ -d "$(ROOTFS_DIR)/usr" ] && [ -s "$(ROOTFS_DIR)/app/src/index.ts" ] && \
	      [ -s "$(ROOTFS_DIR)/usr/local/bin/node" ] && [ -s "$(ROOTFS_DIR)/.image-env.json" ] && \
	      [ "$$(cat "$(ROOTFS_DIR)/.image-env.json")" = "$$image_env" ]; then \
	      echo "rootfs: $(ROOTFS_DIR) is current for $(ROOTFS_KEY)"; \
	      echo "rootfs: free old trees with: arizuko images -i <instance> --prune"; \
	      exit 0; fi; \
	    echo "rootfs: $(ROOTFS_DIR) is incomplete; keep it for inspection" >&2; exit 1; fi; \
	  $(DOCKER_SUDO) mkdir -p "$(dir $(ROOTFS_DIR))"; \
	  stage=$$($(DOCKER_SUDO) mktemp -d "$(dir $(ROOTFS_DIR)).rootfs-partial.XXXXXX"); \
	  $(DOCKER_SUDO) chmod 755 "$$stage"; \
	  echo "rootfs: exporting to $$stage"; \
	  cid=$$($(DOCKER) create "$$image_id" true); \
	  trap 'exit 143' HUP INT TERM; \
	  trap 'rc=$$?; if [ -n "$$cid" ]; then $(DOCKER) rm -f "$$cid" >/dev/null || rc=1; fi; exit $$rc' EXIT; \
	  bash -o pipefail -c '$(DOCKER) export "$$1" | $(DOCKER_SUDO) tar -x -C "$$2"' _ "$$cid" "$$stage"; \
	  $(DOCKER) rm -f "$$cid" >/dev/null; cid=; trap - EXIT HUP INT TERM; \
	  printf '%s\n' "$$image_env" | $(DOCKER_SUDO) tee "$$stage/.image-env.json" >/dev/null; \
	  if ! { test -d "$$stage/usr" && test -s "$$stage/app/src/index.ts" && \
	    test -s "$$stage/usr/local/bin/node" && test -s "$$stage/.image-env.json" && \
	    test "$$(cat "$$stage/.image-env.json")" = "$$image_env"; }; then \
	    echo "rootfs: incomplete export at $$stage" >&2; exit 1; fi; \
	  if [ -e "$(ROOTFS_DIR)" ] || [ -L "$(ROOTFS_DIR)" ]; then \
	    echo "rootfs: $(ROOTFS_DIR) appeared during export; $$stage kept" >&2; exit 1; fi; \
	  $(DOCKER_SUDO) mv -T "$$stage" "$(ROOTFS_DIR)"; \
	  echo "rootfs: $(ROOTFS_DIR)"; \
	  echo "rootfs: free old trees with: arizuko images -i <instance> --prune"

# Old rootfs trees are ~7 GB each and fill the volume (BUGS L359). Freeing them
# is runtime state of an instance, so the operator CLI owns it: `arizuko images`.

BENCH_PAIRS ?= 20
BENCH_MODE ?= microvm
BENCH_ARTIFACT_DIR ?= $(abspath tmp/bench-boot)

# The test binary runs with the release's QEMU and virtiofsd in its own network
# and mount namespaces. Its kernel and rootfs are mounted read-only.
bench-boot:
	@if [ -z "$(DATA_DIR)" ]; then echo "bench-boot: set DATA_DIR=<instance data dir>" >&2; exit 1; fi
	@if [ ! -f "$(KERNEL_DIR)/bzImage" ]; then \
	  echo "bench-boot: no kernel at $(KERNEL_DIR) — run \`make kernel DATA_DIR=$(DATA_DIR)\`" >&2; exit 1; fi
	@if [ ! -f "$(KERNEL_DIR)/initrd.gz" ] || [ ! -d "$(ROOTFS_DIR)" ]; then \
	  echo "bench-boot: kernel initrd or rootfs missing" >&2; exit 1; fi
	@mkdir -p tmp/_bootbench $(BENCH_ARTIFACT_DIR)
	CGO_ENABLED=0 go test -c -o tmp/_bootbench/runed.test ./runed
	@set -eu; \
	  bench_id=arizuko-boot-$$$$; db=$$bench_id-db; net=$$bench_id-net; \
	  cid=$$((1000000 + $$$$)); port=$$((20000 + $$$$ % 20000)); \
	  printf '%s\n' "$$bench_id" > $(BENCH_ARTIFACT_DIR)/runner-name; \
	  runner_pid=; \
	  cleanup() { status=$$?; trap '' INT TERM; trap - EXIT; \
	    for name in "$$bench_id" "$$db"; do \
	      ids=$$($(DOCKER) ps -aq --filter "name=^/$$name$$") || { status=1; continue; }; \
	      if [ -n "$$ids" ]; then $(DOCKER) rm -f "$$name" >/dev/null || status=1; fi; \
	    done; \
	    if [ -n "$$runner_pid" ]; then wait "$$runner_pid" 2>/dev/null || :; fi; \
	    ids=$$($(DOCKER) network ls -q --filter "name=^$$net$$") || status=1; \
	    if [ -n "$$ids" ]; then $(DOCKER) network rm "$$net" >/dev/null || status=1; fi; \
	    exit "$$status"; }; \
	  trap cleanup EXIT; trap 'exit 130' INT; trap 'exit 143' TERM; \
	  $(DOCKER) network create --internal "$$net" >/dev/null; \
	  $(DOCKER) run -d --rm --name "$$db" --network "$$net" \
	    -e EXTENDDB__SERVER__BIND_ADDR=0.0.0.0 \
	    -e EXTENDDB__SERVER__PORT=18080 \
	    -e EXTENDDB__STORAGE__SQLITE__PATH=/var/lib/extenddb/extenddb.sqlite \
	    -e EXTENDDB_DEV_ALLOW_ANY_BIND=1 \
	    ghcr.io/extenddb/extenddb-dev:0.1.11 serve --foreground >/dev/null; \
	  { date -u +%Y-%m-%dT%H:%M:%SZ; cat /proc/loadavg; \
	    awk '/^(MemAvailable|SwapTotal|SwapFree):/ {print}' /proc/meminfo; \
	    for metric in cpu memory io; do echo "$$metric"; cat /proc/pressure/$$metric; done; \
	  } > $(BENCH_ARTIFACT_DIR)/host-before.txt; \
	  $(DOCKER) run --rm --name "$$bench_id" --privileged --network "$$net" \
	    --read-only --tmpfs /tmp:exec,size=2g \
	    --sysctl net.ipv6.conf.default.disable_ipv6=1 \
	    -v $(abspath tmp/_bootbench/runed.test):/bench/runed.test:ro \
	    -v $(abspath $(KERNEL_DIR)):/bench/kernel:ro \
	    -v $(abspath $(ROOTFS_DIR)):/bench/rootfs:ro \
	    -v $(BENCH_ARTIFACT_DIR):/bench/out:rw \
	    -e ARIZUKO_TEST_DYNAMO_ENDPOINT=http://"$$db":18080 \
	    -e RUNED_BENCH_DB_HOST="$$db" \
	    -e RUNED_BENCH_ID="$$bench_id" -e RUNED_BENCH_PAIRS=$(BENCH_PAIRS) \
	    -e RUNED_BENCH_OUTPUT_DIR=/bench/out -e RUNED_BENCH_MODE=$(BENCH_MODE) \
	    -e RUNED_KERNEL_DIR=/bench/kernel -e RUNED_ROOTFS_DIR=/bench/rootfs \
	    -e RUNED_VSOCK_CID_BASE="$$cid" -e RUNED_VSOCK_PORT_BASE="$$port" \
	    -e RUNED_TAP_SUBNET=198.19.0.0/24 \
	    arizuko:latest sh -c 'i=0; until nc -z "$$RUNED_BENCH_DB_HOST" 18080; do \
	      i=$$((i+1)); if [ "$$i" -ge 30 ]; then echo "bench-boot: test store did not start" >&2; exit 1; fi; \
	      sleep 1; done; exec /bench/runed.test -test.v -test.timeout=10m -test.run "^TestGuest(BootsAndReportsOverCtl|TurnOverCtl)$$"' \
	      > $(BENCH_ARTIFACT_DIR)/bench-boot.log 2>&1 & runner_pid=$$!; \
	  if ! wait "$$runner_pid"; then \
	    cat $(BENCH_ARTIFACT_DIR)/bench-boot.log; exit 1; fi; \
	  { date -u +%Y-%m-%dT%H:%M:%SZ; cat /proc/loadavg; \
	    awk '/^(MemAvailable|SwapTotal|SwapFree):/ {print}' /proc/meminfo; \
	    for metric in cpu memory io; do echo "$$metric"; cat /proc/pressure/$$metric; done; \
	  } > $(BENCH_ARTIFACT_DIR)/host-after.txt; \
	  samples=$$(grep -c 'BENCH_SAMPLE' $(BENCH_ARTIFACT_DIR)/bench-boot.log); \
	  if [ "$$samples" -ne "$$((2 * $(BENCH_PAIRS)))" ]; then \
	    echo "bench-boot: $$samples samples, want $$((2 * $(BENCH_PAIRS)))" >&2; exit 1; fi; \
	  grep -E 'BENCH_SAMPLE|BENCH_SUMMARY' $(BENCH_ARTIFACT_DIR)/bench-boot.log

runtime-contract-qemu:
	@bash -euo pipefail -c '\
	  data=$$(realpath "$(DATA_DIR)"); \
	  case "$$data/" in "$(abspath tmp)/"*) ;; *) echo "DATA_DIR must be under $(abspath tmp)/" >&2; exit 1 ;; esac; \
	  kernel=$$(realpath "$(KERNEL_DIR)"); rootfs=$$(realpath "$(ROOTFS_DIR)"); \
	  case "$$kernel/:$$rootfs/" in "$$data/"*:"$$data/"*) ;; *) echo "kernel and rootfs must be under $$data" >&2; exit 1 ;; esac; \
	  for file in "$$kernel/bzImage" "$$kernel/initrd.gz" "$$rootfs/.image-env.json"; do \
	    test -s "$$file" || { echo "missing $$file" >&2; exit 1; }; \
	  done; \
	  work=$$(mktemp -d "$$data/runtime-contract.XXXXXX"); chmod 755 "$$work"; \
	  CGO_ENABLED=0 go test -c -o "$$work/runed.test" ./runed; \
	  name=arizuko-runtime-contract-$$$$; network=$$name-net; db=$$name-db; \
	  cid=$$((1000000 + $$$$)); port=$$((20000 + $$$$ % 20000)); \
	  $(DOCKER) network create --internal "$$network" >/dev/null; \
	  trap '\''$(DOCKER) network rm "$$network" >/dev/null'\'' EXIT; \
	  $(DOCKER) run -d --rm --name "$$db" --network "$$network" \
	    -e EXTENDDB__SERVER__BIND_ADDR=0.0.0.0 -e EXTENDDB__SERVER__PORT=18080 \
	    -e EXTENDDB_DEV_ALLOW_ANY_BIND=1 \
	    -e EXTENDDB__STORAGE__SQLITE__PATH=/var/lib/extenddb/extenddb.sqlite \
	    ghcr.io/extenddb/extenddb-dev:0.1.11 serve --foreground >/dev/null; \
	  trap '\''$(DOCKER) stop "$$db" >/dev/null; $(DOCKER) network rm "$$network" >/dev/null'\'' EXIT; \
	  $(DOCKER) run --rm --init --name "$$name" --network "$$network" --user 0:0 \
	    --network-alias contract-http --network-alias contract-private --network-alias contract-gateway \
	    --device /dev/kvm --device /dev/vhost-vsock --device /dev/net/tun \
	    --cap-add NET_ADMIN --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
	    --sysctl net.ipv6.conf.default.disable_ipv6=1 --sysctl net.ipv4.ip_forward=1 \
	    -v "$$kernel:/kernel:ro" -v "$$rootfs:/rootfs:ro" -v "$$work:/contract:rw" \
	    -e DATA_DIR=/contract -e RUNED_KERNEL_DIR=/kernel -e RUNED_ROOTFS_DIR=/rootfs \
	    -e CONTRACT_CONTROL_IPV6=fd42:c0:ffee::2 \
	    -e ARIZUKO_RUNTIME_CONTRACT=1 -e ARIZUKO_TEST_DYNAMO_ENDPOINT="http://$$db:18080" \
	    -e RUNED_VSOCK_CID_BASE="$$cid" -e RUNED_VSOCK_PORT_BASE="$$port" -e RUNED_TAP_SUBNET=198.19.0.0/24 \
	    -e CONTRACT_DB_HOST="$$db" arizuko:latest sh -ec '\'' \
	      ip -6 addr add "$$CONTRACT_CONTROL_IPV6/128" dev lo nodad; \
	      i=0; until nc -z "$$CONTRACT_DB_HOST" 18080; do \
	        i=$$((i+1)); test "$$i" -lt 30 || { echo "test store did not start" >&2; exit 1; }; sleep 1; \
	      done; exec /contract/runed.test -test.v=test2json -test.count=1 -test.timeout=10m \
	        -test.run "^TestRuntimeContract\$$/^qemu\$$" '\'' \
	    | go tool test2json -t -p github.com/kronael/arizuko/runed | tee "$$work/contract.json"; \
	  rg -q '\''"Action":"pass".*"Test":"TestRuntimeContract/qemu"'\'' "$$work/contract.json"'


runtime-contract-gvisor:
	@bash -euo pipefail -c '\
	  data=$$(realpath "$(DATA_DIR)"); \
	  case "$$data/" in "$(abspath tmp)/"*) ;; *) echo "DATA_DIR must be under $(abspath tmp)/" >&2; exit 1 ;; esac; \
	  mountpoint -q "$$data/gvisor-slots" || { echo "missing shared staging mount $$data/gvisor-slots" >&2; exit 1; }; \
	  work=$$(mktemp -d "$$data/runtime-contract.XXXXXX"); chmod 755 "$$work"; \
	  CGO_ENABLED=0 go test -c -o "$$work/runed.test" ./runed; \
	  name=arizuko-runtime-contract-$$$$; network=$$name-net; db=$$name-db; \
	  $(DOCKER) network create --internal "$$network" >/dev/null; \
	  trap '\''$(DOCKER) network rm "$$network" >/dev/null'\'' EXIT; \
	  $(DOCKER) run -d --rm --name "$$db" --network "$$network" \
	    -e EXTENDDB__SERVER__BIND_ADDR=0.0.0.0 -e EXTENDDB__SERVER__PORT=18080 \
	    -e EXTENDDB_DEV_ALLOW_ANY_BIND=1 \
	    ghcr.io/extenddb/extenddb-dev:0.1.11 serve --foreground >/dev/null; \
	  trap '\''$(DOCKER) stop "$$db" >/dev/null; $(DOCKER) network rm "$$network" >/dev/null'\'' EXIT; \
	  $(DOCKER) run --rm --init --name "$$name" --network "$$network" --user 0:0 \
	    --network-alias contract-http --network-alias contract-private --network-alias contract-gateway \
	    --pid=host --cgroupns=host --cap-add NET_ADMIN --cap-add SYS_ADMIN --cap-add SYS_PTRACE --security-opt apparmor=unconfined \
	    --mount type=bind,src=/run/docker.pid,dst=/run/docker-host.pid,readonly \
	    --mount type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock,readonly \
	    --mount type=bind,src=/usr/bin/runsc,dst=/usr/bin/runsc,readonly \
	    --mount type=bind,src=/usr/bin/gvisor-bin,dst=/usr/bin/gvisor-bin,readonly \
	    -v "$$data:/contract:rw" -v "$$data/gvisor-slots:/contract/gvisor-slots:rw,rshared" \
	    -v "$$work/runed.test:/contract-test:ro" \
	    -e DATA_DIR=/contract -e HOST_DATA_DIR="$$data" \
	    -e RUNED_GUEST_SMP="$${RUNED_GUEST_SMP-}" -e RUNED_GUEST_MEM="$${RUNED_GUEST_MEM-}" \
	    -e RUNED_GVISOR_SCRATCH_UID="$${RUNED_GVISOR_SCRATCH_UID-}" \
	    -e CONTRACT_CONTROL_IPV6=fd42:c0:ffee::2 \
	    -e ARIZUKO_RUNTIME_CONTRACT=1 -e ARIZUKO_TEST_DYNAMO_ENDPOINT="http://$$db:18080" \
	    -e CONTRACT_DB_HOST="$$db" arizuko:latest sh -ec '\'' \
	      ip -6 addr add "$$CONTRACT_CONTROL_IPV6/128" dev lo nodad; \
	      i=0; until nc -z "$$CONTRACT_DB_HOST" 18080; do \
	        i=$$((i+1)); test "$$i" -lt 30 || { echo "test store did not start" >&2; exit 1; }; sleep 1; \
	      done; exec /contract-test -test.v=test2json -test.count=1 -test.timeout=10m \
	        -test.run "^TestRuntimeContract\$$/^gvisor\$$" '\'' \
	    | go tool test2json -t -p github.com/kronael/arizuko/runed | tee "$$work/contract.json"; \
	  rg -q '\''"Action":"pass".*"Test":"TestRuntimeContract/gvisor"'\'' "$$work/contract.json"'

agent:
	make -C ant image DOCKER="$(DOCKER)"

.PHONY: build lint test clean check-skills images agent rootfs bench-boot runtime-contract-qemu runtime-contract-gvisor
