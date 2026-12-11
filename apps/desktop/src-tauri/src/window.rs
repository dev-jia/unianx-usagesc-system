use crate::AppState;
use std::sync::atomic::Ordering;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, WebviewUrl, WebviewWindowBuilder, WindowEvent};

pub const MAIN_WINDOW_LABEL: &str = "main";
pub const TRAY_POPOVER_LABEL: &str = "tray-popover";
pub const POPOVER_WIDTH: f64 = 312.0;
pub const POPOVER_HEIGHT: f64 = 276.0;

pub fn sanitize_target_tab(tab: Option<&str>) -> Option<&'static str> {
    match tab.map(str::trim) {
        Some("overview") => Some("overview"),
        Some("sessions") => Some("sessions"),
        Some("models") => Some("models"),
        Some("settings") => Some("settings"),
        _ => None,
    }
}

pub fn mark_resident_close_if_last_window(app: &AppHandle) {
    if app.webview_windows().len() <= 1 {
        if let Ok(mut guard) = app.state::<AppState>().last_resident_close.lock() {
            *guard = Some(Instant::now());
        }
    }
}

pub fn consume_recent_resident_close(app: &AppHandle) -> bool {
    if let Ok(mut guard) = app.state::<AppState>().last_resident_close.lock() {
        if let Some(ts) = guard.take() {
            return ts.elapsed() < Duration::from_millis(500);
        }
    }
    false
}

/// Opens the main WebView window lazily, or focuses it if already active.
/// When `show_in_menu_bar` is enabled, closing destroys WebView memory and stays resident in tray.
/// When `show_in_menu_bar` is disabled, closing shuts down the Sidecar cleanly and exits the app.
pub fn open_or_focus_main(app: &AppHandle, target_tab: Option<&str>) -> Result<(), String> {
    let tab = sanitize_target_tab(target_tab);

    if let Some(existing) = app.get_webview_window(MAIN_WINDOW_LABEL) {
        let _ = existing.unminimize();
        let _ = existing.show();
        let _ = existing.set_focus();
        if let Some(t) = tab {
            let _ = existing.eval(format!("window.location.hash = '#/{t}';"));
        }
        return Ok(());
    }

    let initial_url = match tab {
        Some(t) => format!("index.html#/{t}"),
        None => "index.html".to_string(),
    };

    let win = WebviewWindowBuilder::new(
        app,
        MAIN_WINDOW_LABEL,
        WebviewUrl::App(initial_url.into()),
    )
    .title("UsageSC")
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
                mark_resident_close_if_last_window(&app_handle);
                let _ = win_clone.destroy();
            } else {
                // Menu bar icon disabled -> closing main window shuts down sidecar and exits app.
                api.prevent_close();
                crate::quit_application(&app_handle);
            }
        }
    });

    Ok(())
}

pub fn close_tray_popover(app: &AppHandle) {
    if let Some(win) = app.get_webview_window(TRAY_POPOVER_LABEL) {
        let state = app.state::<AppState>();
        if !state.quitting.load(Ordering::SeqCst) && state.show_in_menu_bar.load(Ordering::SeqCst) {
            mark_resident_close_if_last_window(app);
        }
        let _ = win.destroy();
    }
}

pub fn compute_popover_physical_position(
    tray_x: f64,
    tray_y: f64,
    tray_w: f64,
    tray_h: f64,
    mon_x: f64,
    mon_y: f64,
    mon_w: f64,
    mon_h: f64,
    scale: f64,
) -> (i32, i32) {
    let eff_scale = if scale > 0.0 { scale } else { 1.0 };
    let pop_w = POPOVER_WIDTH * eff_scale;
    let pop_h = POPOVER_HEIGHT * eff_scale;
    let gap = 6.0 * eff_scale;
    let margin = 8.0 * eff_scale;

    let min_x = mon_x + margin;
    let max_x = (mon_x + mon_w - pop_w - margin).max(min_x);
    let raw_x = tray_x + (tray_w / 2.0) - (pop_w / 2.0);
    let clamped_x = raw_x.clamp(min_x, max_x);

    let min_y = mon_y;
    let max_y = (mon_y + mon_h - pop_h - margin).max(min_y);
    let raw_y = tray_y + tray_h + gap;
    let clamped_y = raw_y.clamp(min_y, max_y);

    (clamped_x.round() as i32, clamped_y.round() as i32)
}

#[cfg(target_os = "macos")]
pub fn toggle_tray_popover(app: &AppHandle, tray_rect: tauri::Rect) -> Result<(), String> {
    if app.get_webview_window(TRAY_POPOVER_LABEL).is_some() {
        close_tray_popover(app);
        return Ok(());
    }

    // Prevent blur-on-mousedown + reopen-on-mouseup race when clicking tray icon to dismiss.
    let blur_recently_closed = {
        let state = app.state::<AppState>();
        let mut guard = state.last_popover_blur_closed_at.lock().ok();
        guard
            .as_mut()
            .and_then(|g| g.take())
            .is_some_and(|ts| ts.elapsed() < Duration::from_millis(250))
    };
    if blur_recently_closed {
        return Ok(());
    }

    let monitors = app.available_monitors().unwrap_or_default();
    let target_monitor = monitors
        .into_iter()
        .find(|mon| {
            let scale = mon.scale_factor();
            let pos = tray_rect.position.to_physical::<f64>(scale);
            let mon_pos = mon.position();
            let mon_size = mon.size();
            let mx = mon_pos.x as f64;
            let my = mon_pos.y as f64;
            let mw = mon_size.width as f64;
            let mh = mon_size.height as f64;
            pos.x >= mx && pos.x < mx + mw && pos.y >= my && pos.y < my + mh
        })
        .or_else(|| app.primary_monitor().ok().flatten());

    let (mon_x, mon_y, mon_w, mon_h, scale) = match target_monitor {
        Some(mon) => {
            let p = mon.position();
            let s = mon.size();
            (
                p.x as f64,
                p.y as f64,
                s.width as f64,
                s.height as f64,
                mon.scale_factor(),
            )
        }
        None => (0.0, 0.0, 1440.0, 900.0, 1.0),
    };

    let tray_pos = tray_rect.position.to_physical::<f64>(scale);
    let tray_size = tray_rect.size.to_physical::<f64>(scale);
    let (px, py) = compute_popover_physical_position(
        tray_pos.x,
        tray_pos.y,
        tray_size.width,
        tray_size.height,
        mon_x,
        mon_y,
        mon_w,
        mon_h,
        scale,
    );

    let win = WebviewWindowBuilder::new(
        app,
        TRAY_POPOVER_LABEL,
        WebviewUrl::App("index.html?mode=tray-popover".into()),
    )
    .title("UsageSC")
    .inner_size(POPOVER_WIDTH, POPOVER_HEIGHT)
    .resizable(false)
    .decorations(false)
    .transparent(true)
    .shadow(true)
    .always_on_top(true)
    .skip_taskbar(true)
    .visible(false)
    .build()
    .map_err(|e| format!("Failed creating tray popover window: {e}"))?;

    let _ = win.set_position(tauri::Position::Physical(tauri::PhysicalPosition::new(px, py)));
    let _ = win.show();
    let _ = win.set_focus();

    let opened_at = Instant::now();
    let app_handle = app.clone();
    win.on_window_event(move |event| match event {
        WindowEvent::Focused(false) => {
            if opened_at.elapsed() < Duration::from_millis(180) {
                return;
            }
            if let Ok(mut guard) = app_handle
                .state::<AppState>()
                .last_popover_blur_closed_at
                .lock()
            {
                *guard = Some(Instant::now());
            }
            close_tray_popover(&app_handle);
        }
        WindowEvent::CloseRequested { api, .. } => {
            api.prevent_close();
            close_tray_popover(&app_handle);
        }
        _ => {}
    });

    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn computes_popover_position_on_retina_centered_and_clamped() {
        // 2x Retina display: 3024x1964, tray icon centered around x=2400, y=0, w=44, h=48
        let (x, y) = compute_popover_physical_position(
            2400.0, 0.0, 44.0, 48.0, 0.0, 0.0, 3024.0, 1964.0, 2.0,
        );
        // pop_w = 624, center = 2422 - 312 = 2110; max_x = 3024 - 624 - 16 = 2384 -> 2110
        // y = 48 + 12 = 60
        assert_eq!(x, 2110);
        assert_eq!(y, 60);

        // Right-edge clamp when tray icon is near right corner
        let (rx, ry) = compute_popover_physical_position(
            2960.0, 0.0, 44.0, 48.0, 0.0, 0.0, 3024.0, 1964.0, 2.0,
        );
        assert_eq!(rx, 2384);
        assert_eq!(ry, 60);
    }

    #[test]
    fn computes_popover_position_on_negative_x_secondary_display() {
        // Secondary display on the left: mon_x = -1920, mon_y = 0, 1920x1080, scale 1.0
        let (x, y) = compute_popover_physical_position(
            -50.0, 0.0, 22.0, 24.0, -1920.0, 0.0, 1920.0, 1080.0, 1.0,
        );
        // max_x = -1920 + 1920 - 312 - 8 = -320
        assert_eq!(x, -320);
        assert_eq!(y, 30);
    }

    #[test]
    fn sanitizes_target_tab() {
        assert_eq!(sanitize_target_tab(Some("settings")), Some("settings"));
        assert_eq!(sanitize_target_tab(Some(" overview ")), Some("overview"));
        assert_eq!(sanitize_target_tab(Some("sessions")), Some("sessions"));
        assert_eq!(sanitize_target_tab(Some("models")), Some("models"));
        assert_eq!(sanitize_target_tab(Some("evil();")), None);
        assert_eq!(sanitize_target_tab(None), None);
    }
}
