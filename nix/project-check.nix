# Evaluates the flakes of the examples and of the template as their users do,
# with this compiler as the input kelp, and builds what they give.
{
  pkgs,
  kelp,
  project,
}:
let
  inherit (pkgs) lib;
  inherit (pkgs.stdenv.hostPlatform) system;
  input.lib = { inherit project; };
  flake = dir: inputs: (import (dir + "/flake.nix")).outputs ({ kelp = input; } // inputs);

  todo = flake ../examples/todo { };
  greeting = flake ../examples/greeting { };
  small = map (name: flake (../examples + "/${name}") { }) [
    "hello"
    "http"
    "readme"
    "users"
  ];
  greeter = flake ../examples/greeter { inherit greeting; };
  template = flake ../template { };

  # A Go package that uses a C library.
  cgo = input.lib.project {
    src = ../tests/nix_cgo;
    main = "Main";
    cgoInputs = pkgs: [ pkgs.zlib ];
  };

  # The Go and the C program of examples/filter, with the library made in the place
  # that its users give it.
  filter =
    let
      flakeOf = flake ../examples/filter { };
      caches = import ./gocache.nix { inherit pkgs; };
    in
    pkgs.runCommandCC "filter-used"
      {
        nativeBuildInputs = [ pkgs.go ];
        checks = lib.attrValues flakeOf.checks.${system};
      }
      ''
        export HOME=$TMPDIR GOPROXY=off GOFLAGS=-buildvcs=false
        ${caches.use [ (import ./go-std-cache.nix { inherit pkgs; }) ]}
        cp -R ${../examples/filter} filter
        chmod -R u+w filter
        cd filter
        ln -sfn ${flakeOf.packages.${system}.filter} filter
        [ "$(go run ./cmd/filter)" = $'10.20 [20 0]\n192.168 [0 20]' ]
        touch "$out"
      '';

  # It builds and runs with Debug.log in it, and its checks refuse it.
  debugging = input.lib.project {
    src = ../tests/nix_debug;
    main = "Main";
  };

  # Go modules for "nix run .#deps" to fetch, in the layout of a module proxy.
  goProxy = pkgs.runCommandLocal "go-proxy" { nativeBuildInputs = [ pkgs.zip ]; } ''
    module() {
      dir=$out/example.org/$1/@v
      mkdir -p "$dir" "example.org/$1@$2/$3"
      echo "$2" >>"$dir/list"
      echo "{\"Version\":\"$2\"}" >"$dir/$2.info"
      printf 'module example.org/%s\n\ngo 1.23\n' "$1" >"$dir/$2.mod"
      cp "$dir/$2.mod" "example.org/$1@$2/go.mod"
      echo "$4" >"example.org/$1@$2/$3/p.go"
      zip -qr "$dir/$2.zip" "example.org/$1@$2"
    }
    for version in v1.0.0 v1.1.0 v1.2.0; do
      module greetlib "$version" . 'package greetlib
    func Greet(name string) string { return "hello, " + name }'
      module shoutlib "$version" loud 'package loud
    func Shout(text string) string { return text + "!" }'
    done
    module unused v1.0.0 . 'package unused'
  '';
  behind = input.lib.project {
    src = ../tests/nix_deps;
    main = "Main";
    packages = [ (input.lib.project { src = ../tests/nix_deps/package; }) ];
  };

  # Releases for the other systems, and the refusal of one that needs C.
  crossed =
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      crossOf =
        settings:
        removeAttrs (project (settings // { inherit systems; })).legacyPackages.${system}.cross [ system ];
      web = crossOf {
        src = ../examples/http;
        main = "Main";
      };
      withC = crossOf {
        src = ../tests/nix_cgo;
        main = "Main";
        cgoInputs = pkgs: [ pkgs.zlib ];
      };
    in
    pkgs.runCommandLocal "crossed" { nativeBuildInputs = [ pkgs.go ]; } (
      lib.concatStrings (
        lib.mapAttrsToList (
          other: programs:
          let
            inherit ((lib.systems.elaborate other).go) GOOS GOARCH;
          in
          ''
            go version -m ${programs.http}/bin/http >built
            grep -q "GOOS=${GOOS}$" built && grep -q "GOARCH=${GOARCH}$" built
            grep -F "this program can only be built on a machine of ${GOOS}/${GOARCH}, because its Go package example.org/nix_cgo/zlib needs C" \
              ${pkgs.testers.testBuildFailure withC.${other}.nix_cgo}/testBuildFailure.log
          ''
        ) web
      )
      + "touch \"$out\"\n"
    );

  # The shell of a project has what it needs, whatever its packages are.
  shell = greeter.devShells.${system}.default;

  # A module name taken twice is an error while evaluating.
  clash = builtins.tryEval (
    (input.lib.project {
      src = ../examples/greeting;
      main = "Greeting";
      packages = [ greeting ];
    }).packages.${system}.default.drvPath
  );

in
assert !clash.success;
pkgs.runCommand "projects"
  {
    # deps runs the user's nix.
    nativeBuildInputs = [
      kelp
      pkgs.nix
    ];
    inherit filter crossed shell;
    checks = lib.concatMap (p: lib.attrValues p.checks.${system}) (
      [
        todo
        greeting
        greeter
        template
      ]
      ++ small
    );
  }
  ''
    equal() { [ "$1" = "$2" ] || { echo "expected: $2"; echo "actual:   $1"; exit 1; }; }
    equal "$(${lib.getExe greeter.packages.${system}.greet} Ann)" "Hello, Ann."
    equal "$(printf 'Ann\nBob\n' | ${
      greeter.packages.${system}.default
    }/bin/greet-all)" $'Hello, Ann.\nHello, Bob.'
    equal "$(${lib.getExe template.packages.${system}.default})" "Hello!"
    TODO_FILE=$PWD/tasks ${lib.getExe todo.packages.${system}.default} add "buy milk"
    grep -q "buy milk" tasks

    equal "$(${lib.getExe cgo.packages.${system}.default})" 300286872

    equal "$(${lib.getExe debugging.packages.${system}.default} 2>seen)" 3
    grep -q "^Main.kelp:7: 3$" seen
    grep -qF 'Main.kelp:7: Process.print("''${Debug.log(1 + 2)}")' \
      ${pkgs.testers.testBuildFailure debugging.checks.${system}.debug}/testBuildFailure.log

    # A project's documentation has that of its packages.
    grep -q '^String greeting(' ${greeter.legacyPackages.${system}.doc}/Greeting.txt

    export HOME=$PWD
    # The package's version, the newest of what is new, and nothing unused.
    cp -R ${../tests/nix_deps} behind
    chmod -R u+w behind
    (
      cd behind
      export GOPROXY=file://${goProxy} GOSUMDB=off
      ${behind.apps.${system}.deps.program}
      equal "$(sed -n 's/^.*\(example.org.* v[0-9.]*\).*/\1/p' go.mod | sort)" \
        $'example.org/greetlib v1.1.0\nexample.org/shoutlib v1.2.0'
      grep -q '^sha256-' vendor.hash
      export KELP_PACKAGES=${../tests/nix_deps/package}
      sh ${./sources.sh} . >sources
      kelp compile-module program --source sources --project . --main Main --name behind --out made
      equal "$(made/bin/behind)" "hello, Ann!"
      rm -r made
      cp go.mod before
      ${behind.apps.${system}.deps.program}
      cmp go.mod before
    )

    cd ${../examples/greeter}
    ${lib.getExe greeter.formatter.${system}} --check
    touch "$out"
  ''
