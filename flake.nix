{
  description = "Yggdrasil password window and agent sign-in";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";
  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
    in {
      packages = nixpkgs.lib.genAttrs systems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          version = (builtins.fromJSON (builtins.readFile ./extension/manifests/shared.json)).version;
        in {
          default = pkgs.buildGoModule {
            pname = "yggdrasil-passwords";
            inherit version;
            src = self;
            vendorHash = "sha256-w9laryb1fca32Cs6iNxKLpnpTbonroJt6hxrolK1g1Y=";
            subPackages = [ "cmd/ygg" ];
            # CLI integration fixtures expect /usr/bin tools outside the Nix sandbox.
            checkPhase = ''
              runHook preCheck
              go test ./internal/window ./internal/install ./packaging
              runHook postCheck
            '';
            # The daemon strips loader environment variables before startup.
            postFixup = ''
              patchelf --add-rpath ${pkgs.gtk3}/lib "$out/bin/ygg"
            '';
            postInstall = ''
              mkdir -p "$out/share/applications"
              cat > "$out/share/applications/yggdrasil.desktop" <<DESKTOP
              [Desktop Entry]
              Type=Application
              Name=Yggdrasil Passwords
              Categories=Utility;Security;
              Terminal=false
              Exec=$out/bin/ygg open
              DESKTOP
            '';
            meta.mainProgram = "ygg";
          };
        });
    };
}
