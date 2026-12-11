pub mod keychain;
pub mod notify;
pub mod prefs;
pub mod sidecar;
pub mod tray;
pub mod window;

use sidecar::{EngineConnection, SidecarHandle};
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use tauri::{AppHandle, Manager, RunEvent, State};
use tauri_plugin_autostart::{MacosLauncher, ManagerExt};
use tauri_plugin_dialog::DialogExt;

pub struct AppState {
    pub conn: EngineConnection,
    pub sidecar: Mutex<Option<SidecarHandle>>,
    pub http: reqwest::Client,
    pub tray_items: Mutex<Option<tray::TrayMenuHandles>>,
    pub quitting: AtomicBool,
    pub show_in_menu_bar: AtomicBool,
    pub prefs_path: PathBuf,
}

#[tauri::command]
fn get_engine_connection(state: State<'_, AppState>) -> EngineConnection {
    state.conn.clone()
}

#[tauri::command]
fn open_main_window(app: AppHandle) -> Result<(), String> {
    window::open_or_focus_main(&app)
}

#[tauri::command]
async fn pick_directory(app: AppHandle) -> Result<Option<String>, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let picked = app.dialog().file().blocking_pick_folder();
        Ok(picked.and_then(|fp| fp.into_path().ok().map(|p| p.to_string_lossy().to_string())))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
fn get_autostart_enabled(app: AppHandle) -> bool {
    app.autolaunch().is_enabled().unwrap_or(false)
}

#[tauri::command]
fn set_autostart_enabled(app: AppHandle, enabled: bool) -> Result<bool, String> {
    let al = app.autolaunch();
    if enabled {
        al.enable().map_err(|e| e.to_string())?;
    } else {
        al.disable().map_err(|e| e.to_string())?;
    }
    if let Ok(guard) = app.state::<AppState>().tray_items.lock() {
        if let Some(handles) = guard.as_ref() {
            let _ = handles.autostart_item.set_checked(enabled);
        }
    }
    Ok(enabled)
}

#[tauri::command]
fn get_show_in_menu_bar(state: State<'_, AppState>) -> bool {
    state.show_in_menu_bar.load(Ordering::SeqCst)
}

#[tauri::command]
fn set_show_in_menu_bar(app: AppHandle, state: State<'_, AppState>, visible: bool) -> Result<bool, String> {
    state.show_in_menu_bar.store(visible, Ordering::SeqCst);
    let _ = prefs::save_prefs(&state.prefs_path, &prefs::DesktopPrefs { show_in_menu_bar: visible });
    if let Some(tray) = app.tray_by_id("main-tray") {
        tray.set_visible(visible).map_err(|e| e.to_string())?;
    }
    Ok(visible)
}

pub fn run() {
    let (conn, sidecar_handle) = sidecar::start_or_connect(None)
        .expect("Failed to start usagesc Go core sidecar");

    let prefs_path = prefs::resolve_prefs_path(&conn.data_dir);
    let initial_prefs = prefs::load_prefs(&prefs_path);

    let http = reqwest::Client::builder()
        .timeout(std::time::Duration::from_secs(10))
        .build()
        .expect("Failed creating local HTTP client");

    let state = AppState {
        conn,
        sidecar: Mutex::new(sidecar_handle),
        http,
        tray_items: Mutex::new(None),
        quitting: AtomicBool::new(false),
        show_in_menu_bar: AtomicBool::new(initial_prefs.show_in_menu_bar),
        prefs_path,
    };

    let app = tauri::Builder::default()
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            Some(vec![]),
        ))
        .plugin(tauri_plugin_dialog::init())
        .manage(state)
        .invoke_handler(tauri::generate_handler![
            get_engine_connection,
            keychain::set_desktop_secret,
            keychain::get_desktop_secrets_status,
            keychain::get_desktop_secrets,
            get_autostart_enabled,
            set_autostart_enabled,
            get_show_in_menu_bar,
            set_show_in_menu_bar,
            open_main_window,
            pick_directory,
        ])
        .setup(|app| {
            let handle = app.handle().clone();
            tray::init_tray(&handle).map_err(|e| std::io::Error::new(std::io::ErrorKind::Other, e))?;
            if !handle.state::<AppState>().show_in_menu_bar.load(Ordering::SeqCst) {
                if let Some(t) = handle.tray_by_id("main-tray") {
                    let _ = t.set_visible(false);
                }
            }

            // Hydrate OS Keychain credentials into Go daemon memory without writing plaintext to disk
            let hydrate_app = handle.clone();
            tauri::async_runtime::spawn(async move {
                let secrets = keychain::load_all_secrets();
                let st = hydrate_app.state::<AppState>();
                let _ = keychain::hydrate_engine_secrets(&st.http, &st.conn, &secrets).await;
            });

            notify::spawn_sse_and_poll_loop(handle.clone());
            let _ = window::open_or_focus_main(&handle);
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("error while building usagesc desktop application");

    app.run(|app_handle, event| {
        let state = app_handle.state::<AppState>();
        match event {
            RunEvent::ExitRequested { api, .. } => {
                // Keep tray and Go daemon running when main WebView is destroyed on window close.
                if !state.quitting.load(Ordering::SeqCst) {
                    api.prevent_exit();
                }
            }
            RunEvent::Exit => {
                if let Ok(mut guard) = state.sidecar.lock() {
                    if let Some(mut handle) = guard.take() {
                        handle.shutdown();
                    }
                }
            }
            _ => {}
        }
    });
}
