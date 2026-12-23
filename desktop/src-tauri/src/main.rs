#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::net::{TcpStream, UdpSocket};
use std::time::Duration;
use tauri_plugin_notification::NotificationExt;
use tauri_plugin_shell::ShellExt;

fn detect_lan_ipv4() -> Option<String> {
    // Non-routed UDP bind discovers the host's active office LAN interface IPv4 address without sending packets.
    let sock = UdpSocket::bind("0.0.0.0:0").ok()?;
    sock.connect("192.0.2.1:80").ok()?;
    let addr = sock.local_addr().ok()?;
    if addr.ip().is_ipv4() && !addr.ip().is_loopback() {
        return Some(addr.ip().to_string());
    }
    None
}

fn is_local_server_listening() -> bool {
    TcpStream::connect_timeout(
        &"127.0.0.1:8080".parse().unwrap(),
        Duration::from_millis(250),
    )
    .is_ok()
}

#[tauri::command]
fn get_lan_hint() -> String {
    match detect_lan_ipv4() {
        Some(ip) => format!("http://{}:8080", ip),
        None => "http://127.0.0.1:8080".to_string(),
    }
}

#[tauri::command]
fn check_server_health() -> bool {
    is_local_server_listening()
}

#[tauri::command]
fn send_desktop_notification(app: tauri::AppHandle, title: String, body: String) -> Result<(), String> {
    app.notification()
        .builder()
        .title(&title)
        .body(&body)
        .show()
        .map_err(|e| e.to_string())
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![
            get_lan_hint,
            check_server_health,
            send_desktop_notification
        ])
        .setup(|app| {
            // In production Windows builds, spawn the embedded Go server sidecar
            // only if the Windows service (CAComplianceServer) is not already listening on :8080.
            #[cfg(not(debug_assertions))]
            {
                if !is_local_server_listening() {
                    if let Ok(cmd) = app.shell().sidecar("ca-server") {
                        let _ = cmd.spawn();
                    }
                }
            }
            let _ = app;
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("error while running CA Compliance Tauri desktop application");
}
