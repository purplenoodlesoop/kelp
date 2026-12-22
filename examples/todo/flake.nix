{
  description = "A task list in a text file";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs =
    { kelp, ... }:
    kelp.lib.project {
      src = ./.;
      main = "Main";
    };
}
