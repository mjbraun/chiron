# Day-to-day targets. `make deploy` is meant to run ON the sprite, from the
# checkout at /home/sprite/src/chiron, and swaps the served binary the way
# scripts/sprite-deploy.sh does from the Mac. The gate, the shared server
# (who is let in, change requests, builds) and the development agent are
# not Chiron's: personal-apps deploys them (sprite/deploy).

GO      := cd server-go && go
SERVED  := /home/sprite/chiron
APPS    := /home/sprite/apps
BIN     := $(SERVED)/bin/chiron-server

.PHONY: test lint deploy deploy-mcp app-build

# On the sprite (which also serves the book, on 8 GB) the suite runs two
# packages at a time and without browser renders, so a test run never
# competes with the reader for memory. On a Mac renders are on; RENDER=0
# turns them off.
RENDER ?= $(shell [ -d /.sprite ] && echo 0 || echo 1)

test:
	cd server-go && CHIRON_RENDER=$(RENDER) go test -p 2 ./...
	node scripts/test-book-js.mjs

lint:
	$(GO) run ./cmd/corpus-lint ../corpus
	$(GO) run ./cmd/corpus-lint ../corpus-v2

# Build, keep yesterday's binary under a dated name, swap, restart, verify.
# The book server sits on 8081 behind the gate, which answers for it
# under /chiron on 8080.
deploy: test
	$(GO) build -ldflags="-s -w" -o $(BIN).new ./cmd/chiron-server
	[ -f $(BIN) ] && cp $(BIN) $(BIN).$$(date +%b%d | tr A-Z a-z) || true
	mv $(BIN).new $(BIN)
	# The served corpus is a copy, not the checkout: the files the server
	# reads at build time (the authoring contract, the source index) go
	# with the binary. Unit files stay: they are the live book.
	mkdir -p $(SERVED)/corpus/sources
	cp corpus/authoring-spec.md $(SERVED)/corpus/authoring-spec.md
	cp corpus/sources/index.yaml $(SERVED)/corpus/sources/index.yaml
	sprite-env services restart chiron-server
	sleep 3
	@printf 'server /ping  %s\n' "$$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8081/ping)"
	@printf 'gate   /chiron/ping  %s\n' "$$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/chiron/ping)"

# Chiron built and signed on the MacBook by apple-build by hand
# (~/dev/mjbraun/personal-apps, mac/; SPRITE-DEV-PLAN.md phases E and H).
# The agent does the same itself for a request, before it merges:
# push main there, build it, bring the build back under the shared
# tree's builds/chiron/<token>/, where the sprite offers it to the devices.
app-build:
	git push -q macbook main
	@out=$$(ssh macbook build chiron main); id=$$(echo "$$out" | tail -1); \
	  case "$$id" in ""|"==>"*) echo "the build on the MacBook failed:"; echo "$$out" | tail -15; exit 1;; esac; \
	  json=$$(ssh macbook fetch chiron $$id build.json) && \
	  token=$$(echo "$$json" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') && \
	  dir=$(APPS)/builds/chiron/$$token && mkdir -p $$dir && \
	  for f in $$(echo "$$json" | python3 -c 'import json,sys; print(" ".join(json.load(sys.stdin)["files"]))'); do ssh macbook fetch chiron $$id $$f > $$dir/$$f; done && \
	  ln -sfn $$token $(APPS)/builds/chiron/latest && \
	  python3 -c 'import json,sys; b=json.load(open(sys.argv[1])); print("build", b["id"], b["status"], b["version"], "(%d)" % b["build"], "tests", b.get("tests"))' $$dir/build.json

# The MCP server for Matt's apps (SPRITE-DEV-PLAN.md phase I): Claude on
# his devices reaches the bookshelf and files change requests through it.
# It needs the gate's key, to speak to the book server and the shared one
# and to know the device that approves a code; the key is read from the
# server's service definition and never printed. The gate hands it /mcp,
# /oauth and /.well-known.
deploy-mcp:
	$(GO) build -ldflags="-s -w" -o $(SERVED)/bin/personal-mcp ./cmd/personal-mcp
	@key=$$(sprite-env services list | python3 -c 'import json,sys; print(next(s["env"].get("CHIRON_AUTH_TOKEN","") for s in json.load(sys.stdin) if s["name"]=="chiron-server"))'); \
	[ -n "$$key" ] || { echo "chiron-server carries no CHIRON_AUTH_TOKEN" >&2; exit 1; }; \
	sprite-env services list | grep -q '"personal-mcp"' && sprite-env services delete personal-mcp >/dev/null; \
	sprite-env services create personal-mcp --cmd $(SERVED)/bin/personal-mcp \
	  --args "-listen,127.0.0.1:8083,-issuer,$$(sprite-env info | python3 -c 'import json,sys; print(json.load(sys.stdin)["sprite_url"])'),-book,http://127.0.0.1:8081,-shared,http://127.0.0.1:8082,-apps,$(APPS)/apps.yaml,-state,$(SERVED)/state/mcp,-auth,$(APPS)/state/auth" \
	  --env "CHIRON_AUTH_TOKEN=$$key" --dir $(SERVED) >/dev/null
	sleep 2
	@printf 'mcp metadata  %s\n' "$$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8083/.well-known/oauth-authorization-server)"
	@printf 'mcp /mcp      %s (401 is right: no token)\n' "$$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:8083/mcp)"
