#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use tauri_plugin_shell::ShellExt;

#[tauri::command]
fn get_lan_hint() -> String {
    "http://127.0.0.1:8080".to_string()
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![get_lan_hint])
        .setup(|app| {
            // In production Windows builds, spawn the embedded Go server sidecar
            // unless the Windows service (CAComplianceServer) is already listening on :8080.
            #[cfg(not(debug_assertions))]
            {
                if let Ok(cmd) = app.shell().sidecar("ca-server") {
                    let _ = cmd.spawn();
                }
            }
            let _ = app;
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("error while running CA Compliance Tauri desktop application");
}
