{
  # Kelp and Go's standard library come compiled from here.
  nixConfig = {
    extra-substituters = [ "https://kelp.cachix.org" ];
    extra-trusted-public-keys = [
      "kelp.cachix.org-1:GgImd5oMm+wrKKQp8CZoYwxRtiYiahs4z9EBu0Wxf9M="
    ];
  };

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      main = "Main";
    };
}
