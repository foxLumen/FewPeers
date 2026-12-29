SHELL := /bin/bash

.PHONY: app ui test check core-test browser-test native-test pipe-tests

app: ui node_modules/.electron-ready
	bash scripts/mac-app.sh

node_modules/.fewpeers-ready: package-lock.json package.json
	npm ci --ignore-scripts --no-audit --no-fund
	touch "$@"

node_modules/.electron-ready: node_modules/.fewpeers-ready
	node node_modules/electron/install.js
	touch "$@"

ui: node_modules/.fewpeers-ready
	npm run check
	npm run build

check: core-test browser-test native-test host-test usage-test board-test settings-test chat-test

test: check

core-test:
	go test -race -count=1 ./...
	go vet ./...

pipe-tests:
	mkdir -p build
	go test -c -o build/pipe-tests ./cmd/fewpeers

browser-test: ui pipe-tests
	npm test

native-test: ui pipe-tests
	bash scripts/native-test.sh

.PHONY: release-test
host-test: ui
	node --test tests/electron-policy.mjs tests/worktree-git.mjs tests/attachment-policy.mjs tests/host-wait.mjs tests/host-helpers.mjs tests/login.mjs

release-test: app pipe-tests
	codesign --verify --deep --strict build/FewPeers.app
	node tests/electron-launch.mjs
	node tests/electron-workflows.mjs
	node tests/electron-harness.mjs
	node tests/client-consent.mjs
	python3 -I tests/release_core.py build/FewPeers.app

.PHONY: usage-test host-test
usage-test: node_modules/.fewpeers-ready
	node tests/usage-math.mjs
	node tests/usage-estimates.mjs
	node tests/usage-view.mjs

.PHONY: board-test
board-test: node_modules/.fewpeers-ready
	node tests/board-view.mjs

.PHONY: settings-test
settings-test: node_modules/.fewpeers-ready
	node tests/settings-view.mjs

.PHONY: chat-test
chat-test: node_modules/.fewpeers-ready
	node tests/chat-view.mjs
	node tests/draft-folder.mjs
	node tests/history-view.mjs
	node tests/workspace-images.mjs
	node tests/transfer-view.mjs
	node tests/model-picker.mjs
