DAEMONS = authd routd runed onbod dashd proxyd webd teled discd emaid slakd gitd googd
# COMPONENTS are sibling pieces with their own Makefile and README. They live
# in this monorepo but are orthogonal: their code does not import
# arizuko-internal packages. egress is what runed starts per spawn (egress/README.md).
COMPONENTS = egress anteval

# DOCKER may be overridden by the caller for hosts where the invoking user is
# in the docker group (then `make image DOCKER=docker`). Default is
# `sudo docker` so `make image` works consistently across dev hosts.
DOCKER ?= sudo docker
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

OUT ?= .
DOCKER_TARGETS = $(addprefix docker-build-,arizuko egress $(DAEMONS))

docker-build: $(DOCKER_TARGETS)

docker-build-arizuko:
	CGO_ENABLED=1 go build -o $(OUT)/arizuko ./cmd/arizuko/

# egress is a COMPONENT, not a daemon, and it is in the image anyway: runed
# starts it per turn as a host process, not as a container from EGRESS_IMAGE.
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
test:
	go test ./... -count=1 -short -timeout 1800s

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

image: check-skills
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
	$(DOCKER_BUILD) -t arizuko-davd -f davd/Dockerfile .
	$(DOCKER_BUILD) -t whisper sidecar/whisper
	make -C ant image DOCKER="$(DOCKER)"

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

.PHONY: build lint test clean check-skills image agent runtime-contract-gvisor
