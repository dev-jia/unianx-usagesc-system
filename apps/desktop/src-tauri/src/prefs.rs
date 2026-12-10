use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct DesktopPrefs {
    pub show_in_menu_bar: bool,
}

impl Default for DesktopPrefs {
    fn default() -> Self {
        Self {
            show_in_menu_bar: true,
        }
    }
}

pub fn resolve_prefs_path(data_dir: &str) -> PathBuf {
    let trimmed = data_dir.trim();
    if !trimmed.is_empty() {
        return PathBuf::from(trimmed).join("desktop-prefs.json");
    }
    dirs_fallback().join("desktop-prefs.json")
}

fn dirs_fallback() -> PathBuf {
    #[cfg(target_os = "windows")]
    if let Ok(app_data) = std::env::var("APPDATA") {
        if !app_data.trim().is_empty() {
            return PathBuf::from(app_data).join("usagesc");
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        if !home.trim().is_empty() {
            return PathBuf::from(home).join(".config").join("usagesc");
        }
    }
    std::env::temp_dir().join("usagesc")
}

pub fn load_prefs(path: &Path) -> DesktopPrefs {
    match std::fs::read_to_string(path) {
        Ok(raw) => serde_json::from_str::<DesktopPrefs>(&raw).unwrap_or_default(),
        Err(_) => DesktopPrefs::default(),
    }
}

pub fn save_prefs(path: &Path, prefs: &DesktopPrefs) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("create prefs dir: {e}"))?;
    }
    let json = serde_json::to_string_pretty(prefs).map_err(|e| e.to_string())?;
    std::fs::write(path, json).map_err(|e| format!("write prefs: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn prefs_default_and_roundtrip() {
        let dir = std::env::temp_dir().join(format!("usagesc-prefs-test-{}", std::process::id()));
        let path = dir.join("desktop-prefs.json");
        let _ = std::fs::remove_dir_all(&dir);

        assert_eq!(load_prefs(&path), DesktopPrefs { show_in_menu_bar: true });

        let custom = DesktopPrefs { show_in_menu_bar: false };
        save_prefs(&path, &custom).expect("save prefs");
        assert_eq!(load_prefs(&path), custom);

        let _ = std::fs::remove_dir_all(&dir);
    }
}
