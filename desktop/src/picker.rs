//! The system's folder picker.

use std::path::PathBuf;

use tauri::WebviewWindow;

const TITLE: &str = "Choose a repository";

/// Asks for a folder. None means the dialog was cancelled.
#[cfg(target_os = "linux")]
pub async fn choose_folder(window: WebviewWindow) -> Option<PathBuf> {
    use gtk::prelude::*;
    use gtk::{FileChooserAction, FileChooserDialog, ResponseType};

    // GTK may be used on the main thread only.
    let (sender, mut receiver) = tauri::async_runtime::channel(1);
    let parent = window.clone();
    window
        .run_on_main_thread(move || {
            let dialog = FileChooserDialog::with_buttons(
                Some(TITLE),
                parent.gtk_window().ok().as_ref(),
                FileChooserAction::SelectFolder,
                &[
                    ("_Cancel", ResponseType::Cancel),
                    ("_Open", ResponseType::Accept),
                ],
            );
            dialog.set_modal(true);
            // Its Recent view, the default, offers no folders to choose.
            dialog.set_current_folder(gtk::glib::home_dir());
            dialog.set_default_response(ResponseType::Accept);
            dialog.connect_response(move |dialog, response| {
                let chosen = (response == ResponseType::Accept)
                    .then(|| dialog.filename())
                    .flatten();
                let _ = sender.try_send(chosen);
                // SAFETY: nothing uses the dialog after its response.
                unsafe { dialog.destroy() };
            });
            dialog.show();
        })
        .ok()?;
    receiver.recv().await.flatten()
}

/// Asks for a folder. None means the dialog was cancelled.
#[cfg(not(target_os = "linux"))]
pub async fn choose_folder(window: WebviewWindow) -> Option<PathBuf> {
    tauri::async_runtime::spawn_blocking(move || {
        let dialog = rfd::AsyncFileDialog::new()
            .set_title(TITLE)
            .set_parent(&window);
        tauri::async_runtime::block_on(dialog.pick_folder())
            .map(|folder| folder.path().to_path_buf())
    })
    .await
    .ok()
    .flatten()
}
