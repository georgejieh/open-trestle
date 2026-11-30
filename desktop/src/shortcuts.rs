//! The menu's shortcuts on Windows. While the page has the focus, WebView2
//! takes every key, so the window's menu never sees them.

use tauri::{AppHandle, Manager, WebviewWindow};
use webview2_com::AcceleratorKeyPressedEventHandler;
use webview2_com::Microsoft::Web::WebView2::Win32::{
    COREWEBVIEW2_KEY_EVENT_KIND, COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN,
    COREWEBVIEW2_PHYSICAL_KEY_STATUS,
};
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    GetKeyState, VK_CONTROL, VK_F5, VK_MENU, VK_SHIFT,
};

use crate::{QUIT, RELOAD, SWITCH};

/// The menu item that a key stands for.
fn item(key: u32, control: bool, other: bool) -> Option<&'static str> {
    match (u8::try_from(key).ok()?, control, other) {
        (b'R', true, false) => Some(RELOAD),
        (b'O', true, false) => Some(SWITCH),
        (b'Q', true, false) => Some(QUIT),
        (key, false, false) if u16::from(key) == VK_F5 => Some(RELOAD),
        _ => None,
    }
}

fn down(key: u16) -> bool {
    // SAFETY: a plain system call.
    unsafe { GetKeyState(i32::from(key)) < 0 }
}

/// Runs the menu item of a shortcut that is pressed in the page.
pub fn handle(window: &WebviewWindow, run: fn(&AppHandle, &str)) -> tauri::Result<()> {
    let app = window.app_handle().clone();
    window.with_webview(move |webview| {
        let handler = AcceleratorKeyPressedEventHandler::create(Box::new(move |_, args| {
            let Some(args) = args else {
                return Ok(());
            };
            let mut kind = COREWEBVIEW2_KEY_EVENT_KIND::default();
            let mut key = 0;
            let mut status = COREWEBVIEW2_PHYSICAL_KEY_STATUS::default();
            // SAFETY: the calls get valid pointers.
            unsafe {
                args.KeyEventKind(&mut kind)?;
                args.VirtualKey(&mut key)?;
                args.PhysicalKeyStatus(&mut status)?;
            }
            if kind != COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN {
                return Ok(());
            }
            let Some(id) = item(key, down(VK_CONTROL), down(VK_SHIFT) || down(VK_MENU)) else {
                return Ok(());
            };
            // SAFETY: a plain call.
            unsafe { args.SetHandled(true)? };
            // Not from inside the handler: Quit ends the web view.
            if !status.WasKeyDown.as_bool() {
                let app = app.clone();
                tauri::async_runtime::spawn(async move {
                    let handle = app.clone();
                    let _ = app.run_on_main_thread(move || run(&handle, id));
                });
            }
            Ok(())
        }));
        let mut token = 0;
        // SAFETY: the pointer is valid, and the web view keeps the handler.
        let _ = unsafe {
            webview
                .controller()
                .add_AcceleratorKeyPressed(&handler, &mut token)
        };
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keys_stand_for_menu_items() {
        for (key, control, other, expected) in [
            (u32::from(b'R'), true, false, Some(RELOAD)),
            (u32::from(b'O'), true, false, Some(SWITCH)),
            (u32::from(b'Q'), true, false, Some(QUIT)),
            (u32::from(VK_F5), false, false, Some(RELOAD)),
            (u32::from(b'O'), false, false, None),
            (u32::from(b'R'), true, true, None),
            (u32::from(VK_F5), true, false, None),
            (u32::from(b'K'), true, false, None),
            (0x1_0000 + u32::from(b'Q'), true, false, None),
        ] {
            assert_eq!(
                item(key, control, other),
                expected,
                "{key} {control} {other}"
            );
        }
    }
}
