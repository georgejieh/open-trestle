fn main() {
    // Listing the commands makes Tauri check every call against
    // capabilities/main.json, which grants them to the bundled page only.
    let manifest =
        tauri_build::AppManifest::new().commands(&["list_recent", "pick_folder", "open_recent"]);
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(manifest))
        .expect("the Tauri build step failed");
}
