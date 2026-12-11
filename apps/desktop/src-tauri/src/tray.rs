use crate::{window, AppState};
use serde::Deserialize;
use tauri::image::Image;
use tauri::menu::{CheckMenuItem, CheckMenuItemBuilder, MenuBuilder, MenuItem, MenuItemBuilder};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, Wry};
use tauri_plugin_autostart::ManagerExt;

#[derive(Debug, Clone, Deserialize)]
pub struct TrayWindowBlock {
    pub remaining_sec: i64,
    pub total_tokens: i64,
}

#[derive(Debug, Clone, Deserialize)]
pub struct TraySummary {
    pub today_cost_display: f64,
    pub today_tokens: i64,
    pub currency: String,
    #[serde(default)]
    pub has_estimated: bool,
    pub active_window: Option<TrayWindowBlock>,
    pub sync_provider: String,
    pub last_synced_ms: i64,
    pub sync_status: String,
}

pub struct TrayMenuHandles {
    pub summary_item: Option<MenuItem<Wry>>,
    pub window_item: Option<MenuItem<Wry>>,
    pub sync_item: Option<MenuItem<Wry>>,
    pub autostart_item: CheckMenuItem<Wry>,
}

pub fn format_compact_tokens(n: i64) -> String {
    let v = n.max(0) as f64;
    if v >= 1_000_000_000.0 {
        format!("{:.2}B", v / 1_000_000_000.0)
    } else if v >= 1_000_000.0 {
        format!("{:.2}M", v / 1_000_000.0)
    } else if v >= 1_000.0 {
        format!("{:.1}K", v / 1_000.0)
    } else {
        n.max(0).to_string()
    }
}

pub fn format_duration(sec: i64) -> String {
    let s = sec.max(0);
    let h = s / 3600;
    let m = (s % 3600) / 60;
    if h > 0 {
        format!("{h}h {m}m")
    } else if m > 0 {
        format!("{m}m")
    } else {
        "<1m".to_string()
    }
}

pub fn format_tray_lines(s: &TraySummary) -> (String, String, String) {
    let sym = if s.currency == "CNY" { "¥" } else { "$" };
    let est = if s.has_estimated { "~" } else { "" };
    let line1 = format!(
        "UsageSC · Today {sym}{:.2}{est} / {} tokens",
        s.today_cost_display,
        format_compact_tokens(s.today_tokens)
    );

    let line2 = match &s.active_window {
        Some(w) => format!(
            "5h window: {} ({} left)",
            format_compact_tokens(w.total_tokens),
            format_duration(w.remaining_sec)
        ),
        None => "5h window: idle".to_string(),
    };

    let line3 = if s.sync_provider.is_empty() || s.sync_provider == "none" {
        "Sync: Local only".to_string()
    } else if s.sync_status == "error" {
        format!("Sync: Error ({})", s.sync_provider)
    } else if s.sync_status == "syncing" {
        format!("Sync: Syncing ({})", s.sync_provider)
    } else if s.last_synced_ms > 0 {
        format!("Sync: {} ({})", s.sync_status, s.sync_provider)
    } else {
        format!("Sync: Ready ({})", s.sync_provider)
    };

    (line1, line2, line3)
}

pub fn init_tray(app: &AppHandle) -> Result<(), String> {
    let open_item = MenuItemBuilder::with_id("open_dashboard", "Open Dashboard")
        .build(app)
        .map_err(|e| e.to_string())?;
    let sync_now_item = MenuItemBuilder::with_id("sync_now", "Sync Now")
        .build(app)
        .map_err(|e| e.to_string())?;

    let autostart_enabled = app.autolaunch().is_enabled().unwrap_or(false);
    let autostart_item = CheckMenuItemBuilder::with_id("autostart_toggle", "Launch at Startup")
        .checked(autostart_enabled)
        .build(app)
        .map_err(|e| e.to_string())?;

    let quit_item = MenuItemBuilder::with_id("quit_app", "Quit UsageSC")
        .build(app)
        .map_err(|e| e.to_string())?;

    #[cfg(target_os = "macos")]
    let (menu, summary_item, window_item, sync_item) = {
        let menu = MenuBuilder::new(app)
            .item(&open_item)
            .item(&sync_now_item)
            .separator()
            .item(&autostart_item)
            .item(&quit_item)
            .build()
            .map_err(|e| e.to_string())?;
        (menu, None, None, None)
    };

    #[cfg(not(target_os = "macos"))]
    let (menu, summary_item, window_item, sync_item) = {
        let summary_item = MenuItemBuilder::with_id("tray_summary", "UsageSC · Today $0.00 / 0 tokens")
            .enabled(false)
            .build(app)
            .map_err(|e| e.to_string())?;
        let window_item = MenuItemBuilder::with_id("tray_window", "5h window: idle")
            .enabled(false)
            .build(app)
            .map_err(|e| e.to_string())?;
        let sync_item = MenuItemBuilder::with_id("tray_sync", "Sync: Local only")
            .enabled(false)
            .build(app)
            .map_err(|e| e.to_string())?;
        let menu = MenuBuilder::new(app)
            .item(&summary_item)
            .separator()
            .item(&window_item)
            .item(&sync_item)
            .separator()
            .item(&open_item)
            .item(&sync_now_item)
            .separator()
            .item(&autostart_item)
            .item(&quit_item)
            .build()
            .map_err(|e| e.to_string())?;
        (menu, Some(summary_item), Some(window_item), Some(sync_item))
    };

    let icon = Image::from_bytes(include_bytes!("../icons/tray.png"))
        .map_err(|e| format!("Invalid tray icon PNG: {e}"))?;

    if let Ok(mut guard) = app.state::<AppState>().tray_items.lock() {
        *guard = Some(TrayMenuHandles {
            summary_item,
            window_item,
            sync_item,
            autostart_item,
        });
    }

    TrayIconBuilder::with_id("main-tray")
        .icon(icon)
        .tooltip("UsageSC")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "open_dashboard" => {
                window::close_tray_popover(app);
                let _ = window::open_or_focus_main(app, None);
            }
            "sync_now" => {
                let app_handle = app.clone();
                tauri::async_runtime::spawn(async move {
                    let state = app_handle.state::<AppState>();
                    let url = format!("{}/api/v1/sync/trigger", state.conn.base_url);
                    let _ = state
                        .http
                        .post(url)
                        .bearer_auth(&state.conn.token)
                        .json(&serde_json::json!({ "scan": true, "push": true, "pull": true }))
                        .send()
                        .await;
                    refresh_tray_summary(&app_handle).await;
                });
            }
            "autostart_toggle" => {
                let al = app.autolaunch();
                let next = !al.is_enabled().unwrap_or(false);
                let ok = if next { al.enable() } else { al.disable() };
                if ok.is_ok() {
                    if let Ok(guard) = app.state::<AppState>().tray_items.lock() {
                        if let Some(handles) = guard.as_ref() {
                            let _ = handles.autostart_item.set_checked(next);
                        }
                    }
                }
            }
            "quit_app" => {
                crate::quit_application(app);
            }
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                rect,
                ..
            } = event
            {
                #[cfg(target_os = "macos")]
                {
                    let _ = window::toggle_tray_popover(tray.app_handle(), rect);
                }
                #[cfg(not(target_os = "macos"))]
                {
                    let _ = rect;
                    let _ = window::open_or_focus_main(tray.app_handle(), None);
                }
            }
        })
        .build(app)
        .map_err(|e| format!("Failed creating tray icon: {e}"))?;

    Ok(())
}

pub async fn refresh_tray_summary(app: &AppHandle) {
    let state = app.state::<AppState>();
    let url = format!("{}/api/v1/tray-summary", state.conn.base_url);
    let resp = match state.http.get(url).bearer_auth(&state.conn.token).send().await {
        Ok(r) if r.status().is_success() => r,
        _ => return,
    };
    let summary: TraySummary = match resp.json().await {
        Ok(s) => s,
        Err(_) => return,
    };

    let (line1, line2, line3) = format_tray_lines(&summary);
    if let Ok(guard) = state.tray_items.lock() {
        if let Some(handles) = guard.as_ref() {
            if let Some(item) = handles.summary_item.as_ref() {
                let _ = item.set_text(&line1);
            }
            if let Some(item) = handles.window_item.as_ref() {
                let _ = item.set_text(&line2);
            }
            if let Some(item) = handles.sync_item.as_ref() {
                let _ = item.set_text(&line3);
            }
        }
    }
    if let Some(tray) = app.tray_by_id("main-tray") {
        let _ = tray.set_tooltip(Some(&line1));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn formats_tray_lines_usd_and_cny() {
        let active = TraySummary {
            today_cost_display: 3.42,
            today_tokens: 1_840_000,
            currency: "USD".to_string(),
            has_estimated: true,
            active_window: Some(TrayWindowBlock {
                remaining_sec: 8040,
                total_tokens: 420_000,
            }),
            sync_provider: "github".to_string(),
            last_synced_ms: 1790000000000,
            sync_status: "synced".to_string(),
        };
        let (l1, l2, l3) = format_tray_lines(&active);
        assert_eq!(l1, "UsageSC · Today $3.42~ / 1.84M tokens");
        assert_eq!(l2, "5h window: 420.0K (2h 14m left)");
        assert_eq!(l3, "Sync: synced (github)");

        let idle_cny = TraySummary {
            today_cost_display: 0.0,
            today_tokens: 512,
            currency: "CNY".to_string(),
            has_estimated: false,
            active_window: None,
            sync_provider: "none".to_string(),
            last_synced_ms: 0,
            sync_status: "disabled".to_string(),
        };
        let (c1, c2, c3) = format_tray_lines(&idle_cny);
        assert_eq!(c1, "UsageSC · Today ¥0.00 / 512 tokens");
        assert_eq!(c2, "5h window: idle");
        assert_eq!(c3, "Sync: Local only");
    }
}
