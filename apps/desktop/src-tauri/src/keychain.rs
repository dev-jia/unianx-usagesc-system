use crate::sidecar::EngineConnection;
use crate::AppState;
use std::collections::HashMap;
use tauri::State;

const SERVICE_NAME: &str = "com.unianx.usagesc";
pub const SECRET_KEYS: &[&str] = &["sync_token", "sync_username", "e2ee_passphrase"];

fn validate_secret_key(key: &str) -> Result<(), String> {
    if SECRET_KEYS.contains(&key) {
        Ok(())
    } else {
        Err(format!("Unsupported secret key: {key}"))
    }
}

pub fn set_secret(key: &str, value: &str) -> Result<(), String> {
    validate_secret_key(key)?;
    let entry = keyring::Entry::new(SERVICE_NAME, key).map_err(|e| e.to_string())?;
    if value.is_empty() {
        match entry.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
            Err(e) => Err(e.to_string()),
        }
    } else {
        entry.set_password(value).map_err(|e| e.to_string())
    }
}

pub fn load_all_secrets() -> HashMap<String, String> {
    let mut out = HashMap::new();
    for key in SECRET_KEYS {
        if let Ok(entry) = keyring::Entry::new(SERVICE_NAME, key) {
            if let Ok(val) = entry.get_password() {
                if !val.is_empty() {
                    out.insert((*key).to_string(), val);
                }
            }
        }
    }
    out
}

pub fn secrets_status() -> HashMap<String, bool> {
    let loaded = load_all_secrets();
    SECRET_KEYS
        .iter()
        .map(|k| ((*k).to_string(), loaded.contains_key(*k)))
        .collect()
}

pub async fn hydrate_engine_secrets(
    client: &reqwest::Client,
    conn: &EngineConnection,
    secrets: &HashMap<String, String>,
) -> Result<(), String> {
    if secrets.is_empty() {
        return Ok(());
    }
    let url = format!("{}/api/v1/secrets/hydrate", conn.base_url);
    let res = client
        .post(url)
        .bearer_auth(&conn.token)
        .json(secrets)
        .send()
        .await
        .map_err(|e| format!("Failed hydrating engine secrets: {e}"))?;
    if !res.status().is_success() {
        return Err(format!("Hydrate secrets rejected with HTTP {}", res.status()));
    }
    Ok(())
}

#[tauri::command]
pub async fn set_desktop_secret(
    key: String,
    value: String,
    state: State<'_, AppState>,
) -> Result<(), String> {
    set_secret(&key, &value)?;
    let mut payload = HashMap::new();
    payload.insert(key, value);
    let url = format!("{}/api/v1/secrets/hydrate", state.conn.base_url);
    let _ = state
        .http
        .post(url)
        .bearer_auth(&state.conn.token)
        .json(&payload)
        .send()
        .await;
    Ok(())
}

#[tauri::command]
pub fn get_desktop_secrets_status() -> HashMap<String, bool> {
    secrets_status()
}

#[tauri::command]
pub fn get_desktop_secrets() -> HashMap<String, String> {
    load_all_secrets()
}
