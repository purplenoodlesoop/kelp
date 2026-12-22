{
  description = "A Kelp package: greetings";

  inputs.kelp.url = "github:purplenoodlesoop/kelp";

  outputs = { kelp, ... }: kelp.lib.project { src = ./.; };
}
