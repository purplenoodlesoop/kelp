{
  description = "A service that watches whether sites are up";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      main = "Main";
    };
}
