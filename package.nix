# SPDX-License-Identifier: GPL-3.0-or-later

{
  lib,
  buildGoModule,
  git,
  jq,
  makeWrapper,
  qrencode,
  zbar,
}:
buildGoModule {
  pname = "oddc";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      (lib.fileset.fileFilter (file: file.hasExt "go") ./.)
      ./catalog
      ./evidence
      ./schemas
      ./tests/contribute/testdata
      ./tests/oddc/testdata
      # The CI tests run the pull request rules.
      ./.github/scripts
      # The update tests take the oddc input from the README.
      ./README.md
      # The field tests check that every closed value is documented.
      ./docs/FIELDS.md
    ];
  };
  vendorHash = null;
  subPackages = [ "cmd/oddc" ];
  # The tests live under tests/ and read the catalog from the source root;
  # the default check would only test subPackages.
  doCheck = true;
  checkPhase = ''
    runHook preCheck
    go test ./...
    runHook postCheck
  '';
  # validate --since compares revisions with git; the release notes test
  # draws QR codes with qrencode and reads them back with zbarimg; the
  # pull request rules read the GitHub API's answers with jq.
  nativeCheckInputs = [
    git
    jq
    qrencode
    zbar
  ];
  # detect, setup and fetch read GitHub with git; release --notes draws QR
  # codes with qrencode.
  nativeBuildInputs = [ makeWrapper ];
  postInstall = ''
    wrapProgram $out/bin/oddc --suffix PATH : ${
      lib.makeBinPath [
        git
        qrencode
      ]
    }
  '';
  meta = {
    description = "Validate, resolve and explain ODDC hardware entities";
    license = lib.licenses.gpl3Plus;
    mainProgram = "oddc";
  };
}
