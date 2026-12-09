{
  description = "Doko — AI-assisted document management system";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      # Systems Doko targets. It is pure Go (CGO_ENABLED=0), so any of these
      # builds; OCR/PDF tooling is pulled in as external binaries for dev/test.
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      devShells = forAllSystems (system:
        let
          pkgs = import nixpkgs { inherit system; };
        in
        {
          default = pkgs.mkShell {
            name = "doko";

            packages = with pkgs; [
              # Toolchain
              go            # >= 1.26 (see go.mod)
              gnumake
              zsh

              # OCR + PDF rasterization (used by the tesseract/pdftoppm adapters)
              tesseract
              poppler-utils  # pdftoppm

              # Optional: for the Postgres integration tests (includes pgvector
              # for semantic search)
              (postgresql_16.withPackages (ps: [ ps.pgvector ]))

              # Documentation
              (python3.withPackages (ps: [ ps.sphinx ]))
            ];

            # Local Ollama is intentionally NOT part of this environment: it is
            # run on the host and reached over http://localhost:11434.
            shellHook = ''
              echo "doko dev shell"
              echo "  go:        $(go version)"
              echo "  tesseract: $(tesseract --version 2>/dev/null | head -n1)"
              echo "  pdftoppm:  $(pdftoppm -v 2>&1 | head -n1)"
              echo
              echo "run the test suite with:  make check   (or: go test ./...)"
            '';
          };
        });
    };
}
