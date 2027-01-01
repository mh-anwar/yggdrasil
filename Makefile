# make check        everything that needs no screen of its own
# make e2e          off-screen; needs Linux with Xvfb, i3, xdotool, strace,
#                   python3, keepassxc, firefox and Playwright's Chromium
# make packages     the files of a release, in packaging/dist/
# make reproducible builds them twice and compares

GO ?= go
NICE = nice -n 19
SYSTEMS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: check vet unit policy targets extension e2e packages reproducible clean

check: vet unit policy extension targets

vet:
	@test -z "$$(gofmt -l cmd internal packaging)" || { echo "gofmt:"; gofmt -l cmd internal packaging; exit 1; }
	$(NICE) $(GO) vet ./...
	CGO_ENABLED=0 GOOS=darwin $(NICE) $(GO) vet ./...
	CGO_ENABLED=0 GOOS=windows $(NICE) $(GO) vet ./...

unit:
	$(NICE) $(GO) test -race ./...

# -count=1 because go test does not know what the go list inside depends on.
policy:
	$(NICE) $(GO) test -count=1 ./internal/policy

targets:
	@for t in $(SYSTEMS); do echo "build $$t"; \
		CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} $(NICE) $(GO) build -trimpath -o /dev/null ./cmd/ygg || exit 1; done

extension:
	node extension/build.mjs
	$(NICE) node --test extension/test/index.js

e2e:
	node extension/build.mjs
	mkdir -p packaging/build
	CGO_ENABLED=0 $(NICE) $(GO) build -trimpath -o packaging/build/ygg ./cmd/ygg
	$(NICE) node test/e2e/run.mjs

packages:
	node extension/build.mjs
	$(NICE) $(GO) run ./packaging -out packaging/dist

reproducible: packages
	$(NICE) $(GO) run ./packaging -out packaging/build/again
	diff -r packaging/dist packaging/build/again
	@echo "Both builds are the same."

clean:
	rm -rf packaging/build packaging/dist
