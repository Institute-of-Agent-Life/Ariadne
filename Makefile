.PHONY: ci setup

ci:
	python3 -I ci/macos.py

setup:
	@test "$$(uname -s)" = Darwin || { echo "Ariadne local CI requires macOS"; exit 1; }
	@test -x .githooks/pre-push || { echo "Missing executable pre-push hook"; exit 1; }
	@hooks=$$(git config --get core.hooksPath || :); \
	if [ -n "$$hooks" ] && [ "$$hooks" != ".githooks" ]; then \
		echo "Existing hooksPath is $$hooks. Integrate .githooks/pre-push there."; exit 1; \
	fi
	git config --local core.hooksPath .githooks
