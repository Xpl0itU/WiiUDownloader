{
  description = "Cross-platform Wii U NUS downloader";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      forAllSystems = nixpkgs.lib.genAttrs [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          # Where os.UserConfigDir() puts the app's titles.json.
          titleDb =
            if pkgs.stdenv.hostPlatform.isDarwin then
              ''"$HOME/Library/Application Support/WiiUDownloader/titles.json"''
            else
              ''"''${XDG_CONFIG_HOME:-$HOME/.config}/WiiUDownloader/titles.json"'';
        in
        {
          default = pkgs.buildGoModule {
            pname = "wiiudownloader";
            version = self.shortRev or self.dirtyShortRev or "dev";
            src = self;
            modRoot = "cmd/WiiUDownloader";
            # go mod vendor would copy the ../.. replace (this whole checkout)
            # into the vendor tree; the module cache holds only dependencies.
            # Update this hash when go.sum changes.
            proxyVendor = true;
            vendorHash = "sha256-/A8h8MuI8moag0RBMJHrdosLdrptol0B+Ezkf/XbXWU=";
            doCheck = false;

            nativeBuildInputs = with pkgs; [
              gobject-introspection
              pkg-config
              (wrapGAppsHook4.override { makeWrapper = makeShellWrapper; })
            ];
            buildInputs = with pkgs; [
              gtk4
              libadwaita
              librsvg
            ];

            postInstall = ''
              mv $out/bin/WiiUDownloader $out/bin/wiiudownloader.tmp
              mv $out/bin/wiiudownloader.tmp $out/bin/wiiudownloader
              install -Dm644 -t $out/share/applications ../../packaging/flatpak/*.desktop
              install -Dm644 -t $out/share/metainfo ../../packaging/flatpak/*.metainfo.xml
              install -Dm644 ../../data/WiiUDownloader.svg \
                $out/share/icons/hicolor/scalable/apps/io.github.xpl0itu.wiiudownloader.svg
            '';

            # No db.go is baked in: on first launch, fetch the title database
            # and import it. Delete titles.json to fetch it again.
            dontWrapGApps = true;
            postFixup = ''
              wrapGApp $out/bin/wiiudownloader --run '[ -e ${titleDb} ] ||
                ${pkgs.lib.getExe pkgs.curl} -4 --compressed -fsSL --retry 3 --retry-delay 3 --max-time 120 -H "User-Agent: NUSspliBuilder/2.2" \
                  "https://napi.v10lator.de/db?t=go" | '"$out"'/bin/.wiiudownloader-wrapped --import-db - ||
                echo "wiiudownloader: could not fetch the title database" >&2'
            '';

            meta = {
              description = "Cross-platform Wii U NUS downloader";
              homepage = "https://github.com/Xpl0itU/WiiUDownloader";
              license = pkgs.lib.licenses.gpl3Only;
              mainProgram = "wiiudownloader";
            };
          };
        }
      );

      devShells = forAllSystems (system: {
        default = nixpkgs.legacyPackages.${system}.mkShell {
          inputsFrom = [ self.packages.${system}.default ];
        };
      });
    };
}
