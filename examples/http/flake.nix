{
  description = "An HTTP server on Go's net/http";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      main = "Main";
    };
}
