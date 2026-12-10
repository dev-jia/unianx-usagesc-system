use serde::{Deserialize, Serialize};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::time::{Duration, Instant};

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct EngineConnection {
    pub port: u16,
    pub token: String,
    pub base_url: String,
    pub version: String,
    pub data_dir: String,
    pub external: bool,
}

#[derive(Debug, Deserialize)]
struct HandshakeLine {
    status: String,
    port: u16,
    token: String,
    #[serde(default)]
    version: String,
    #[serde(default)]
    data_dir: String,
}

pub struct SidecarHandle {
    child: Child,
    stdin: Option<ChildStdin>,
}

impl SidecarHandle {
    /// Drops the stdin pipe so Go `--stdin-watchdog` observes EOF, checkpoints SQLite WAL,
    /// and exits cleanly within 500ms. Falls back to `kill()` if it does not exit in 1.5s.
    pub fn shutdown(&mut self) {
        self.stdin.take();
        let deadline = Instant::now() + Duration::from_millis(1500);
        while Instant::now() < deadline {
            match self.child.try_wait() {
                Ok(Some(_)) => return,
                Ok(None) => std::thread::sleep(Duration::from_millis(30)),
                Err(_) => break,
            }
        }
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl Drop for SidecarHandle {
    fn drop(&mut self) {
        self.shutdown();
    }
}

pub fn parse_handshake_line(line: &str) -> Option<EngineConnection> {
    let trimmed = line.trim();
    if !trimmed.starts_with('{') {
        return None;
    }
    let payload: HandshakeLine = serde_json::from_str(trimmed).ok()?;
    if payload.status != "ready" || payload.port == 0 {
        return None;
    }
    Some(EngineConnection {
        port: payload.port,
        token: payload.token,
        base_url: format!("http://127.0.0.1:{}", payload.port),
        version: payload.version,
        data_dir: payload.data_dir,
        external: false,
    })
}

fn current_target_triple() -> &'static str {
    #[cfg(all(target_os = "windows", target_arch = "x86_64"))]
    return "x86_64-pc-windows-msvc";
    #[cfg(all(target_os = "windows", target_arch = "aarch64"))]
    return "aarch64-pc-windows-msvc";
    #[cfg(all(target_os = "macos", target_arch = "aarch64"))]
    return "aarch64-apple-darwin";
    #[cfg(all(target_os = "macos", target_arch = "x86_64"))]
    return "x86_64-apple-darwin";
    #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
    return "aarch64-unknown-linux-gnu";
    #[cfg(all(target_os = "linux", target_arch = "x86_64"))]
    return "x86_64-unknown-linux-gnu";
}

pub fn find_sidecar_binary() -> Result<PathBuf, String> {
    if let Ok(explicit) = std::env::var("USAGESC_SIDECAR_PATH") {
        let p = PathBuf::from(explicit.trim());
        if p.is_file() {
            return Ok(p);
        }
    }

    let triple = current_target_triple();
    let ext = if cfg!(target_os = "windows") { ".exe" } else { "" };
    let names = [
        format!("usagesc-{triple}{ext}"),
        format!("usagesc{ext}"),
    ];

    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            for name in &names {
                let candidate = dir.join(name);
                if candidate.is_file() {
                    return Ok(candidate);
                }
            }
            let binaries_sub = dir.join("binaries");
            for name in &names {
                let candidate = binaries_sub.join(name);
                if candidate.is_file() {
                    return Ok(candidate);
                }
            }
        }
    }

    let manifest_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
    for name in &names {
        let candidate = manifest_dir.join("binaries").join(name);
        if candidate.is_file() {
            return Ok(candidate);
        }
    }

    Err(format!(
        "Unable to locate usagesc sidecar binary (expected usagesc-{triple}{ext}); run `npm run prepare:sidecar`"
    ))
}

pub fn start_or_connect(data_dir_override: Option<&Path>) -> Result<(EngineConnection, Option<SidecarHandle>), String> {
    if let Ok(ext_url) = std::env::var("USAGESC_EXTERNAL_URL") {
        let trimmed = ext_url.trim().trim_end_matches('/').to_string();
        if !trimmed.is_empty() {
            let port = trimmed
                .rsplit(':')
                .next()
                .and_then(|s| s.parse::<u16>().ok())
                .unwrap_or(18080);
            let token = std::env::var("USAGESC_EXTERNAL_TOKEN").unwrap_or_default();
            return Ok((
                EngineConnection {
                    port,
                    token,
                    base_url: trimmed,
                    version: "external".to_string(),
                    data_dir: String::new(),
                    external: true,
                },
                None,
            ));
        }
    }

    let bin = find_sidecar_binary()?;
    spawn_sidecar_binary(&bin, data_dir_override)
}

pub fn spawn_sidecar_binary(
    bin: &Path,
    data_dir_override: Option<&Path>,
) -> Result<(EngineConnection, Option<SidecarHandle>), String> {
    let mut cmd = Command::new(bin);
    if let Some(dir) = data_dir_override {
        cmd.arg("--data-dir").arg(dir);
    }
    cmd.args(["daemon", "--managed", "--port", "0", "--stdin-watchdog"]);
    cmd.stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x08000000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }

    let mut child = cmd
        .spawn()
        .map_err(|e| format!("Failed to launch usagesc sidecar ({}): {e}", bin.display()))?;

    let stdin = child.stdin.take();
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "Sidecar stdout pipe unavailable".to_string())?;
    let stderr = child.stderr.take();

    if let Some(err_pipe) = stderr {
        std::thread::spawn(move || {
            let reader = BufReader::new(err_pipe);
            for _ in reader.lines() {}
        });
    }

    let (tx, rx) = std::sync::mpsc::channel::<Result<EngineConnection, String>>();
    std::thread::spawn(move || {
        let mut reader = BufReader::new(stdout);
        let mut line = String::new();
        let mut announced = false;
        loop {
            line.clear();
            match reader.read_line(&mut line) {
                Ok(0) => {
                    if !announced {
                        let _ = tx.send(Err("Sidecar exited before printing ready handshake".to_string()));
                    }
                    break;
                }
                Ok(_) => {
                    if !announced {
                        if let Some(conn) = parse_handshake_line(&line) {
                            announced = true;
                            let _ = tx.send(Ok(conn));
                        }
                    }
                }
                Err(err) => {
                    if !announced {
                        let _ = tx.send(Err(format!("Failed reading sidecar stdout: {err}")));
                    }
                    break;
                }
            }
        }
    });

    match rx.recv_timeout(Duration::from_secs(12)) {
        Ok(Ok(conn)) => Ok((conn, Some(SidecarHandle { child, stdin }))),
        Ok(Err(err)) => {
            let _ = child.kill();
            Err(err)
        }
        Err(_) => {
            let _ = child.kill();
            Err("Timed out waiting for usagesc sidecar handshake (12s)".to_string())
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_ready_handshake_ignoring_noise() {
        assert!(parse_handshake_line("starting sqlite...").is_none());
        assert!(parse_handshake_line(r#"{"status":"starting","port":1234,"token":"x"}"#).is_none());
        let conn = parse_handshake_line(
            r#"{"status":"ready","pid":42,"port":54321,"token":"abcdef","version":"0.1.0","data_dir":"/tmp/u"}"#,
        )
        .expect("expected valid handshake");
        assert_eq!(conn.port, 54321);
        assert_eq!(conn.token, "abcdef");
        assert_eq!(conn.base_url, "http://127.0.0.1:54321");
    }

    #[test]
    fn sidecar_handshake_and_stdin_watchdog_exit() {
        let bin = match find_sidecar_binary() {
            Ok(b) => b,
            Err(_) => return, // Skip gracefully if sidecar binary has not been built yet
        };
        let temp_dir = std::env::temp_dir().join(format!(
            "usagesc-sidecar-test-{}",
            std::process::id()
        ));
        let _ = std::fs::create_dir_all(&temp_dir);

        let (conn, handle_opt) =
            spawn_sidecar_binary(&bin, Some(&temp_dir)).expect("spawn sidecar");
        assert!(conn.port > 0);
        assert!(!conn.token.is_empty());

        let mut handle = handle_opt.expect("expected child handle");
        let start = Instant::now();
        handle.shutdown();
        assert!(start.elapsed() < Duration::from_secs(3));
        let _ = std::fs::remove_dir_all(&temp_dir);
    }
}
