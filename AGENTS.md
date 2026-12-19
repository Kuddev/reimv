# ReimV Project Agent Guidelines

- Keep the portable desktop launcher package under 40 MB and never bundle Apple system images or proprietary firmware.
- Follow the layered architecture in `docs/architecture.md` and `docs/arch/README.md`: keep `internal/app` focused on UI presentation over `internal/uiapi`, and keep virtualization/runtime concerns in `internal/daemon`, `internal/engine`, `internal/nativeios`, and `internal/vm`.
- Preserve clean Go module boundaries (`module github.com/Kuddev/reimv`) and keep vendored builds working offline (`go test -mod=vendor ./...`).
- Report test, build, and runtime outcomes strictly based on verified evidence: distinguish accepted VM start, guest readiness, installed IPA, launched process, and verified foreground application.
- Never commit secrets, tokens, or proprietary guest images into the repository.
