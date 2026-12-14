use std::ffi::{c_char, c_void, CStr, CString};
use tauri::Manager;

extern "C" {
    fn RationRequest(
        database: *const c_char,
        method: *const c_char,
        path: *const c_char,
        body: *const c_char,
    ) -> *mut c_char;
    fn free(ptr: *mut c_void);
}

#[tauri::command]
async fn request(
    app: tauri::AppHandle,
    method: String,
    path: String,
    body: String,
) -> Result<String, String> {
    let dir = app.path().app_local_data_dir().map_err(|e| e.to_string())?;
    std::fs::create_dir_all(&dir).map_err(|e| e.to_string())?;
    let database = dir.join("ration.db").to_string_lossy().into_owned();
    tauri::async_runtime::spawn_blocking(move || {
        let convert = |s| CString::new(s).map_err(|_| "Некорректные данные".to_string());
        let database = convert(database)?;
        let method = convert(method)?;
        let path = convert(path)?;
        let body = convert(body)?;
        // Go copies the four inputs synchronously and returns an owned C.CString.
        unsafe {
            let response = RationRequest(
                database.as_ptr(),
                method.as_ptr(),
                path.as_ptr(),
                body.as_ptr(),
            );
            if response.is_null() {
                return Err("Не удалось прочитать данные".to_string());
            }
            let json = CStr::from_ptr(response).to_string_lossy().into_owned();
            free(response.cast());
            Ok(json)
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .invoke_handler(tauri::generate_handler![request])
        .run(tauri::generate_context!())
        .expect("Не удалось открыть приложение");
}
