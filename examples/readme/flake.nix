{
  description = "The program that the README shows";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs = { kelp, ... }: kelp.lib.project { src = ./.; };
}
