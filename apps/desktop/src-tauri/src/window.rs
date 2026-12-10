use crate::AppState;
use std::sync::atomic::Ordering;
use tauri::{AppHandle, Manager, WebviewUrl, WebviewWindowBuilder, WindowEvent};

pub const MAIN_WINDOW_LABEL: &str = "main";

/// Opens the main WebView window lazily, or focuses it if already active.
/// When `show_in_menu_bar` is enabled, closing destroys WebView memory and stays resident in tray.
/// When `show_in_menu_bar` is disabled, closing shuts down the Sidecar cleanly and exits the app.
pub fn open_or_focus_main(app: &AppHandle) -> Result<(), String> {
    if let Some(existing) = app.get_webview_window(MAIN_WINDOW_LABEL) {
        let _ = existing.unminimize();
        let _ = existing.show();
        let _ = existing.set_focus();
        return Ok(());
    }

    let win = WebviewWindowBuilder::new(
        app,
        MAIN_WINDOW_LABEL,
        WebviewUrl::App("index.html".into()),
    )
    .title("usagesc")
    .inner_size(780.0, 820.0)
    .min_inner_size(360.0, 560.0)
    .max_inner_size(840.0, 1400.0)
    .maximizable(false)
    .resizable(true)
    .center()
    .build()
    .map_err(|e| format!("Failed creating main window: {e}"))?;

    let win_clone = win.clone();
    let app_handle = app.clone();
    win.on_window_event(move |event| {
        if let WindowEvent::CloseRequested { api, .. } = event {
            let state = app_handle.state::<AppState>();
            if state.show_in_menu_bar.load(Ordering::SeqCst) {
                // Keep tray/menu-bar resident and destroy WebView completely to free ~100MB RSS.
                api.prevent_close();
                let _ = win_clone.destroy();
            } else {
                // Menu bar icon disabled -> closing main window shuts down sidecar and exits app.
                state.quitting.store(true, Ordering::SeqCst);
                if let Ok(mut guard) = state.sidecar.lock() {
                    if let Some(mut handle) = guard.take() {
                        handle.shutdown();
                    }
                }
                let _ = win_clone.destroy();
                app_handle.exit(0);
            }
        }
    });

    Ok(())
}
