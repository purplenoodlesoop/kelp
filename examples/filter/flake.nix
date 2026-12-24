{
  description = "A filter written in Kelp for a program in Go";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      libraries.filter = {
        module = "Filter";
        c = "filter";
      };
    };
}
