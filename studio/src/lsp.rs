use async_channel::Sender;
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    env,
    ffi::OsString,
    io::{BufRead, BufReader, Read, Write},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    sync::mpsc::{self, Receiver, Sender as UpdateSender},
    thread,
};

const MAX_LSP_MESSAGE_BYTES: usize = 32 * 1024 * 1024;

#[derive(Debug, Clone, Deserialize)]
pub struct LspDiagnostic {
    pub range: DiagnosticRange,
    pub severity: Option<u8>,
    pub source: Option<String>,
    pub message: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct DiagnosticRange {
    pub start: DiagnosticPosition,
    pub end: DiagnosticPosition,
}

#[derive(Debug, Clone, Deserialize)]
pub struct DiagnosticPosition {
    pub line: usize,
    pub character: usize,
}

pub enum LspMessage {
    Diagnostics(Vec<LspDiagnostic>),
    Status(String),
}

/// A resident TellC language-server connection. Updates are always sent as
/// full-buffer didChange notifications because tell-lsp advertises full sync.
pub struct LspClient {
    updates: UpdateSender<String>,
}

impl LspClient {
    pub fn start(
        file_path: PathBuf,
        source: String,
        notifications: Sender<LspMessage>,
    ) -> Self {
        let (updates, receiver) = mpsc::channel();
        thread::spawn(move || {
            if let Err(error) = run_server(file_path, source, receiver, notifications.clone()) {
                let _ = notifications.send_blocking(LspMessage::Status(format!(
                    "TellC LSP unavailable: {error}"
                )));
            }
        });
        Self { updates }
    }

    pub fn update(&self, source: String) -> Result<(), String> {
        self.updates
            .send(source)
            .map_err(|_| "TellC language-server connection has closed".to_string())
    }
}

fn discover_server() -> Result<OsString, String> {
    if let Some(executable) = env::var_os("TELL_LSP_EXECUTABLE") {
        return Ok(executable);
    }
    discover_on_path("tell-lsp")
}

pub fn discover_compiler() -> Result<OsString, String> {
    if let Some(executable) = env::var_os("TELL_C_EXECUTABLE") {
        return Ok(executable);
    }
    discover_on_path("tellc")
}

fn discover_on_path(name: &str) -> Result<OsString, String> {
    let path_value = env::var_os("PATH").unwrap_or_default();
    for directory in env::split_paths(&path_value) {
        let candidate = directory.join(name);
        if candidate.is_file() {
            return Ok(candidate.into_os_string());
        }
        if cfg!(windows) {
            let windows_candidate = directory.join(format!("{name}.exe"));
            if windows_candidate.is_file() {
                return Ok(windows_candidate.into_os_string());
            }
        }
    }
    Err(format!(
        "could not find {name} on PATH; set {} to its executable path",
        if name == "tell-lsp" { "TELL_LSP_EXECUTABLE" } else { "TELL_C_EXECUTABLE" }
    ))
}

fn file_uri(path: &Path) -> String {
    let absolute = path.canonicalize().unwrap_or_else(|_| path.to_path_buf());
    let mut value = absolute.to_string_lossy().replace('\\', "/");
    if cfg!(windows) && !value.starts_with('/') {
        value.insert(0, '/');
    }
    let mut uri = String::from("file://");
    for byte in value.bytes() {
        if byte.is_ascii_alphanumeric() || matches!(byte, b'/' | b'-' | b'_' | b'.' | b'~' | b':') {
            uri.push(byte as char);
        } else {
            uri.push_str(&format!("%{byte:02X}"));
        }
    }
    uri
}

fn write_message(writer: &mut impl Write, message: &Value) -> Result<(), String> {
    let body = serde_json::to_vec(message).map_err(|error| error.to_string())?;
    write!(writer, "Content-Length: {}\r\n\r\n", body.len())
        .map_err(|error| format!("could not write LSP frame header: {error}"))?;
    writer
        .write_all(&body)
        .and_then(|_| writer.flush())
        .map_err(|error| format!("could not write LSP frame body: {error}"))
}

fn read_message(reader: &mut impl BufRead) -> Result<Value, String> {
    let mut content_length = None;
    loop {
        let mut header = String::new();
        let count = reader
            .read_line(&mut header)
            .map_err(|error| format!("could not read LSP frame header: {error}"))?;
        if count == 0 {
            return Err("TellC language server closed its output".into());
        }
        if header == "\r\n" || header == "\n" {
            break;
        }
        if let Some((name, value)) = header.trim_end_matches(&['\r', '\n'][..]).split_once(':') {
            if name.eq_ignore_ascii_case("Content-Length") {
                if content_length.is_some() {
                    return Err("LSP frame contains duplicate Content-Length headers".into());
                }
                let length = value
                    .trim()
                    .parse::<usize>()
                    .map_err(|_| "LSP frame has an invalid Content-Length".to_string())?;
                if length > MAX_LSP_MESSAGE_BYTES {
                    return Err(format!("LSP frame exceeds {MAX_LSP_MESSAGE_BYTES} bytes"));
                }
                content_length = Some(length);
            }
        }
    }
    let length = content_length.ok_or_else(|| "LSP frame omitted Content-Length".to_string())?;
    let mut body = vec![0; length];
    reader
        .read_exact(&mut body)
        .map_err(|error| format!("could not read LSP frame body: {error}"))?;
    serde_json::from_slice(&body).map_err(|error| format!("invalid LSP JSON: {error}"))
}

fn run_server(
    file_path: PathBuf,
    source: String,
    updates: Receiver<String>,
    notifications: Sender<LspMessage>,
) -> Result<(), String> {
    let executable = discover_server()?;
    let mut child = Command::new(executable)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|error| format!("could not start tell-lsp: {error}"))?;

    let result = run_connected_server(
        &mut child,
        file_path,
        source,
        updates,
        notifications.clone(),
    );
    if result.is_err() {
        let _ = child.kill();
    }
    let _ = child.wait();
    result
}

fn run_connected_server(
    child: &mut Child,
    file_path: PathBuf,
    source: String,
    updates: Receiver<String>,
    notifications: Sender<LspMessage>,
) -> Result<(), String> {
    let mut stdin = child
        .stdin
        .take()
        .ok_or_else(|| "tell-lsp stdin pipe was unavailable".to_string())?;
    let stdout = child
        .stdout
        .take()
        .ok_or_else(|| "tell-lsp stdout pipe was unavailable".to_string())?;
    let stderr = child
        .stderr
        .take()
        .ok_or_else(|| "tell-lsp stderr pipe was unavailable".to_string())?;

    let stderr_reader = thread::spawn(move || {
        let mut contents = String::new();
        let mut reader = BufReader::new(stderr);
        let _ = reader.read_to_string(&mut contents);
        contents
    });

    let mut stdout = BufReader::new(stdout);
    write_message(
        &mut stdin,
        &json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "initialize",
            "params": {
                "processId": null,
                "rootUri": null,
                "capabilities": {},
                "clientInfo": {"name": "Tell Studio", "version": "0.1.0"}
            }
        }),
    )?;

    let initialize_response = loop {
        let message = read_message(&mut stdout)?;
        if message.get("id").and_then(Value::as_i64) == Some(1) {
            break message;
        }
    };
    if let Some(error) = initialize_response.get("error") {
        return Err(format!("initialize request failed: {error}"));
    }

    write_message(&mut stdin, &json!({"jsonrpc":"2.0","method":"initialized","params":{}}))?;
    let uri = file_uri(&file_path);
    write_message(
        &mut stdin,
        &json!({
            "jsonrpc":"2.0",
            "method":"textDocument/didOpen",
            "params":{
                "textDocument":{
                    "uri":uri,
                    "languageId":"tell",
                    "version":1,
                    "text":source
                }
            }
        }),
    )?;
    write_message(
        &mut stdin,
        &json!({
            "jsonrpc":"2.0",
            "method":"textDocument/didChange",
            "params":{
                "textDocument":{"uri":uri,"version":2},
                "contentChanges":[{"text":source}]
            }
        }),
    )?;

    let _ = notifications.send_blocking(LspMessage::Status(
        "TellC LSP connected · diagnostics cover the typed TellC subset".into(),
    ));

    let reader_notifications = notifications.clone();
    let reader = thread::spawn(move || {
        loop {
            let message = match read_message(&mut stdout) {
                Ok(message) => message,
                Err(error) => {
                    let _ = reader_notifications.send_blocking(LspMessage::Status(format!(
                        "TellC LSP connection ended: {error}"
                    )));
                    break;
                }
            };
            if message.get("method").and_then(Value::as_str)
                != Some("textDocument/publishDiagnostics")
            {
                continue;
            }
            let diagnostics = message
                .get("params")
                .and_then(|params| params.get("diagnostics"))
                .cloned()
                .unwrap_or_else(|| Value::Array(Vec::new()));
            match serde_json::from_value::<Vec<LspDiagnostic>>(diagnostics) {
                Ok(diagnostics) => {
                    let _ = reader_notifications
                        .send_blocking(LspMessage::Diagnostics(diagnostics));
                }
                Err(error) => {
                    let _ = reader_notifications.send_blocking(LspMessage::Status(format!(
                        "Could not decode TellC diagnostics: {error}"
                    )));
                }
            }
        }
    });

    let mut version = 2_i64;
    while let Ok(next_source) = updates.recv() {
        version += 1;
        if let Err(error) = write_message(
            &mut stdin,
            &json!({
                "jsonrpc":"2.0",
                "method":"textDocument/didChange",
                "params":{
                    "textDocument":{"uri":uri,"version":version},
                    "contentChanges":[{"text":next_source}]
                }
            }),
        ) {
            let _ = notifications.send_blocking(LspMessage::Status(format!(
                "Could not update TellC diagnostics: {error}"
            )));
            break;
        }
    }

    let _ = write_message(
        &mut stdin,
        &json!({"jsonrpc":"2.0","id":2,"method":"shutdown","params":null}),
    );
    let _ = write_message(&mut stdin, &json!({"jsonrpc":"2.0","method":"exit"}));
    drop(stdin);
    let _ = reader.join();
    let stderr_text = stderr_reader.join().unwrap_or_default();
    if !stderr_text.trim().is_empty() {
        let _ = notifications
            .send_blocking(LspMessage::Status(stderr_text.trim().to_string()));
    }
    Ok(())
}
