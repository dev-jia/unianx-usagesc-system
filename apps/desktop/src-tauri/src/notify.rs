use crate::{tray, AppState};
use futures_util::StreamExt;
use serde_json::Value;
use std::sync::atomic::Ordering;
use std::time::Duration;
use tauri::{AppHandle, Manager};
use tauri_plugin_notification::NotificationExt;

/// Parses complete SSE `\n\n` blocks from `buf`, leaving any partial trailing frame in `buf`.
pub fn parse_sse_frames(buf: &mut String) -> Vec<(String, String)> {
    let mut normalized = buf.replace("\r\n", "\n");
    let mut frames = Vec::new();

    while let Some(idx) = normalized.find("\n\n") {
        let block = normalized[..idx].to_string();
        normalized = normalized[idx + 2..].to_string();

        if block.trim().is_empty() {
            continue;
        }
        let mut event_name = "message".to_string();
        let mut data_lines = Vec::new();
        for line in block.lines() {
            if let Some(rest) = line.strip_prefix("event:") {
                event_name = rest.trim().to_string();
            } else if let Some(rest) = line.strip_prefix("data:") {
                data_lines.push(rest.trim().to_string());
            }
        }
        if !data_lines.is_empty() {
            frames.push((event_name, data_lines.join("\n")));
        }
    }

    *buf = normalized;
    frames
}

pub fn format_budget_alert(data: &Value) -> Option<(String, String)> {
    let rule = data.get("rule_name")?.as_str().unwrap_or("Budget");
    let level = data.get("level").and_then(|v| v.as_str()).unwrap_or("warn");
    let metric = data.get("metric").and_then(|v| v.as_str()).unwrap_or("cost_usd");
    let cur = data.get("current_value").and_then(|v| v.as_f64()).unwrap_or(0.0);
    let limit = data.get("limit_value").and_then(|v| v.as_f64()).unwrap_or(0.0);

    let title = if level == "exceeded" {
        format!("UsageSC · Budget exceeded: {rule}")
    } else {
        format!("UsageSC · Budget warning: {rule}")
    };
    let body = if metric == "cost_usd" {
        format!("Current ${cur:.2} / limit ${limit:.2}")
    } else {
        format!("Current {:.0} tokens / limit {:.0}", cur, limit)
    };
    Some((title, body))
}

pub fn spawn_sse_and_poll_loop(app: AppHandle) {
    // Periodic 60s tray refresh loop
    let poll_app = app.clone();
    tauri::async_runtime::spawn(async move {
        tray::refresh_tray_summary(&poll_app).await;
        let mut interval = tokio::time::interval(Duration::from_secs(60));
        interval.tick().await;
        loop {
            interval.tick().await;
            if poll_app.state::<AppState>().quitting.load(Ordering::SeqCst) {
                break;
            }
            tray::refresh_tray_summary(&poll_app).await;
        }
    });

    // Authenticated SSE subscriber for tray_dirty, budget_alert, and sync_error
    tauri::async_runtime::spawn(async move {
        let mut backoff_sec = 2u64;
        loop {
            let state = app.state::<AppState>();
            if state.quitting.load(Ordering::SeqCst) {
                break;
            }
            let url = format!("{}/api/v1/events/stream", state.conn.base_url);
            let req = state
                .http
                .get(&url)
                .bearer_auth(&state.conn.token)
                .send()
                .await;

            match req {
                Ok(resp) if resp.status().is_success() => {
                    backoff_sec = 2;
                    let mut stream = resp.bytes_stream();
                    let mut buf = String::new();
                    while let Some(chunk) = stream.next().await {
                        if app.state::<AppState>().quitting.load(Ordering::SeqCst) {
                            return;
                        }
                        let Ok(bytes) = chunk else { break };
                        buf.push_str(&String::from_utf8_lossy(&bytes));
                        for (ev, raw_data) in parse_sse_frames(&mut buf) {
                            match ev.as_str() {
                                "tray_dirty" | "scan_completed" | "sync_state" => {
                                    tray::refresh_tray_summary(&app).await;
                                }
                                "budget_alert" => {
                                    if let Ok(val) = serde_json::from_str::<Value>(&raw_data) {
                                        if let Some((title, body)) = format_budget_alert(&val) {
                                            let _ = app
                                                .notification()
                                                .builder()
                                                .title(title)
                                                .body(body)
                                                .show();
                                        }
                                    }
                                }
                                "sync_error" => {
                                    tray::refresh_tray_summary(&app).await;
                                    let body = serde_json::from_str::<Value>(&raw_data)
                                        .ok()
                                        .and_then(|v| v.get("message").and_then(|m| m.as_str()).map(|s| s.to_string()))
                                        .unwrap_or_else(|| raw_data.clone());
                                    let _ = app
                                        .notification()
                                        .builder()
                                        .title("UsageSC · Sync warning")
                                        .body(body)
                                        .show();
                                }
                                _ => {}
                            }
                        }
                    }
                }
                _ => {}
            }

            if app.state::<AppState>().quitting.load(Ordering::SeqCst) {
                break;
            }
            tokio::time::sleep(Duration::from_secs(backoff_sec)).await;
            backoff_sec = (backoff_sec * 2).min(15);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_sse_chunks_and_retains_partial_tail() {
        let mut buf = String::from(
            "event: connected\ndata: {\"ok\":true}\n\nevent: budget_alert\ndata: {\"rule_name\":\"Daily\",\"level\":\"warn\"}\n\nevent: tray_dirty\ndata: {\"ingested\":",
        );
        let frames = parse_sse_frames(&mut buf);
        assert_eq!(frames.len(), 2);
        assert_eq!(frames[0].0, "connected");
        assert_eq!(frames[1].0, "budget_alert");
        assert_eq!(buf, "event: tray_dirty\ndata: {\"ingested\":");
    }

    #[test]
    fn formats_budget_alert_notification() {
        let v: Value = serde_json::json!({
            "rule_name": "Monthly cap",
            "level": "exceeded",
            "metric": "cost_usd",
            "current_value": 52.4,
            "limit_value": 50.0
        });
        let (title, body) = format_budget_alert(&v).unwrap();
        assert_eq!(title, "UsageSC · Budget exceeded: Monthly cap");
        assert_eq!(body, "Current $52.40 / limit $50.00");
    }
}
