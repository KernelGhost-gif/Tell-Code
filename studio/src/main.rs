mod buffer;
mod lsp;
mod source_map;
mod trace;
mod rewind;
mod reports;

use buffer::SourceBuffer;
use gpui::{
    div, px, rgb, size, App, Bounds, Context, FocusHandle, KeyDownEvent, MouseButton, Render, Window,
    WindowBounds, WindowOptions, prelude::*,
};
use gpui_platform::application;
use lsp::{LspClient, LspDiagnostic, LspMessage};
use std::{
    env, fs,
    io::Read,
    path::PathBuf,
    process::{Command, Stdio},
    sync::atomic::{AtomicU64, Ordering},
    thread,
};
use trace::{JsonlDecoder, TraceMessage, TraceState};
use rewind::{RunHistory, RunRecord};
use reports::{ReportKind, ReportOutput, ReportState};

struct Studio {
    focus_handle: FocusHandle,
    buffer: SourceBuffer,
    status: String,
    diagnostics: String,
    trace: TraceState,
    selected_line: usize,
    lsp_client: Option<LspClient>,
    lsp_status: String,
    lsp_diagnostics: Vec<LspDiagnostic>,
    llvm_status: String,
    llvm_stdout: String,
    llvm_stdout_bytes: Vec<u8>,
    llvm_exit_code: Option<i32>,
    llvm_success: Option<bool>,
    history: RunHistory,
    active_run: Option<ActiveRun>,
    reports: ReportState,
}

impl Studio {
    fn new(_window: &mut Window, cx: &mut Context<Self>, source_path: Option<PathBuf>) -> Self {
        match SourceBuffer::new(source_path) {
            Ok(buffer) => {
                let selected_line = buffer.cursor_position().0;
                let history = RunHistory::load_for_source(buffer.path());
                Self {
                    focus_handle: cx.focus_handle(),
                    buffer,
                    status: "Ready · Ctrl/⌘+S to save · Ctrl/⌘+R to trace".into(),
                    diagnostics: String::new(),
                    trace: TraceState::default(),
                    selected_line,
                    lsp_client: None,
                    lsp_status: "TellC LSP not started".into(),
                    lsp_diagnostics: Vec::new(),
                    llvm_status: "LLVM AOT has not been run".into(),
                    llvm_stdout: String::new(),
                    llvm_stdout_bytes: Vec::new(),
                    llvm_exit_code: None,
                    llvm_success: None,
                    history,
                    active_run: None,
                    reports: ReportState::default(),
                }
            }
            Err(error) => {
                let buffer = SourceBuffer::new(None).expect("create an empty Tell buffer");
                let history = RunHistory::load_for_source(buffer.path());
                Self {
                    focus_handle: cx.focus_handle(),
                    buffer,
                    status: format!("Could not open file: {error}"),
                    diagnostics: String::new(),
                    trace: TraceState::default(),
                    selected_line: 1,
                    lsp_client: None,
                    lsp_status: "TellC LSP not started".into(),
                    lsp_diagnostics: Vec::new(),
                    llvm_status: "LLVM AOT has not been run".into(),
                    llvm_stdout: String::new(),
                    llvm_stdout_bytes: Vec::new(),
                    llvm_exit_code: None,
                    llvm_success: None,
                    history,
                    active_run: None,
                    reports: ReportState::default(),
                }
            }
        }
    }

    fn save(&mut self) {
        match self.buffer.save() {
            Ok(path) => self.status = format!("Saved {}", path.display()),
            Err(error) => self.status = format!("Save failed: {error}"),
        }
    }

    fn ensure_lsp(&mut self, path: PathBuf, source: String, cx: &mut Context<Self>) {
        if let Some(client) = self.lsp_client.as_ref() {
            if let Err(error) = client.update(source) {
                self.lsp_status = error;
            }
            return;
        }

        let (sender, receiver) = async_channel::unbounded();
        self.lsp_client = Some(LspClient::start(path, source, sender));
        self.lsp_status = "Starting tell-lsp · checking typed TellC subset".into();
        cx.spawn(async move |this, cx| {
            while let Ok(message) = receiver.recv().await {
                let _ = this.update(cx, |view, cx| {
                    match message {
                        LspMessage::Diagnostics(diagnostics) => {
                            view.lsp_diagnostics = diagnostics;
                        }
                        LspMessage::Status(status) => {
                            view.lsp_status = status;
                        }
                    }
                    cx.notify();
                });
            }
        })
        .detach();
    }

    fn run_current(&mut self, cx: &mut Context<Self>) {
        let path = match self.buffer.save() {
            Ok(path) => path.to_path_buf(),
            Err(error) => {
                self.status = format!("Save before trace failed: {error}");
                cx.notify();
                return;
            }
        };
        let source_snapshot = self.buffer.text().to_string();
        self.ensure_lsp(path.clone(), source_snapshot.clone(), cx);
        self.active_run = Some(ActiveRun { path: path.clone(), source: source_snapshot, started_at_unix_ms: RunRecord::now_unix_ms() });

        let executable = env::var_os("TELL_NATIVE_EXECUTABLE").unwrap_or_else(|| "tell".into());
        self.status = format!("Tracing {}", path.display());
        self.trace.clear();
        self.diagnostics.clear();
        self.llvm_success = None;
        self.llvm_exit_code = None;
        self.llvm_stdout.clear();
        self.llvm_stdout_bytes.clear();
        self.llvm_status = "Run LLVM to compare this Go execution".into();

        let (sender, receiver) = async_channel::bounded(128);
        thread::spawn(move || run_trace_process(executable, path, sender));
        cx.spawn(async move |this, cx| {
            while let Ok(message) = receiver.recv().await {
                let finished = matches!(&message, TraceMessage::Finished { .. });
                let _ = this.update(cx, |view, cx| {
                    match message {
                        TraceMessage::Event(event) => view.trace.apply(event),
                        TraceMessage::ReaderError(error) => {
                            view.diagnostics.push_str(&error);
                            view.diagnostics.push('\n');
                        }
                        TraceMessage::Finished { exit_code, stderr } => {
                            if !stderr.is_empty() {
                                view.diagnostics.push_str(&stderr);
                            }
                            view.status = match exit_code {
                                Some(0) => "Trace finished · Go interpreter".into(),
                                Some(code) => format!("Trace process exited with {code}"),
                                None => "Trace process did not report an exit status".into(),
                            };
                            view.archive_finished_run(exit_code);
                        }
                    }
                    cx.notify();
                });
                if finished {
                    break;
                }
            }
        })
        .detach();
        cx.notify();
    }

    fn archive_finished_run(&mut self, exit_code: Option<i32>) {
        let Some(active) = self.active_run.take() else { return; };
        let success = self.trace.run_success.unwrap_or(exit_code == Some(0));
        let record = RunRecord::new(
            active.path,
            active.source,
            self.trace.events.iter().cloned().collect(),
            self.trace.stdout.clone(),
            exit_code,
            success,
            active.started_at_unix_ms,
        );
        match self.history.record(record) {
            Ok(()) => self.status.push_str(" · saved to Run Rewind"),
            Err(error) => {
                self.diagnostics.push_str("Run history was not saved: ");
                self.diagnostics.push_str(&error);
            }
        }
    }

    fn restore_selected_run(&mut self, direction: i8) {
        let selected = match direction {
            -1 => self.history.select_older(),
            1 => self.history.select_newer(),
            _ => self.history.select_latest(),
        };
        if let Some(record) = selected.cloned() {
            self.buffer.replace_text(&record.source);
            self.selected_line = self.buffer.cursor_position().0;
            self.trace = TraceState::default();
            for event in record.events.iter().cloned() {
                self.trace.apply(event);
            }
            self.status = format!(
                "Rewound · {} · source {} · {} statements · unsaved snapshot",
                record.id,
                record.source_hash,
                record.statement_count()
            );
        }
    }

    fn rewind_older(&mut self, cx: &mut Context<Self>) {
        self.restore_selected_run(-1);
        cx.notify();
    }

    fn rewind_newer(&mut self, cx: &mut Context<Self>) {
        self.restore_selected_run(1);
        cx.notify();
    }

    fn run_report(&mut self, kind: ReportKind, cx: &mut Context<Self>) {
        let path = match self.buffer.save() {
            Ok(path) => path.to_path_buf(),
            Err(error) => {
                self.reports.fail(kind, format!("Save before report failed: {error}"));
                cx.notify();
                return;
            }
        };
        self.reports.mark_loading(kind);
        if kind == ReportKind::Race {
            self.reports.race_drawer_open = true;
        }
        let executable = env::var_os("TELL_NATIVE_EXECUTABLE").unwrap_or_else(|| "tell".into());
        let (sender, receiver) = async_channel::bounded(1);
        thread::spawn(move || {
            let result = run_report_process(executable, kind, path);
            let _ = sender.send_blocking(result);
        });
        cx.spawn(async move |this, cx| {
            if let Ok(result) = receiver.recv().await {
                let _ = this.update(cx, |view, cx| {
                    match result {
                        Ok(report) => view.reports.complete(kind, report),
                        Err(error) => view.reports.fail(kind, error),
                    }
                    cx.notify();
                });
            }
        })
        .detach();
        cx.notify();
    }

    fn run_effects_report(&mut self, cx: &mut Context<Self>) {
        self.run_report(ReportKind::Effects, cx);
    }

    fn run_jit_report(&mut self, cx: &mut Context<Self>) {
        self.run_report(ReportKind::JitInspect, cx);
    }

    fn run_xray_report(&mut self, cx: &mut Context<Self>) {
        self.run_report(ReportKind::XRay, cx);
    }

    fn run_race_report(&mut self, cx: &mut Context<Self>) {
        if self.reports.race_drawer_open {
            self.reports.race_drawer_open = false;
            cx.notify();
        } else {
            self.run_report(ReportKind::Race, cx);
        }
    }

    fn run_llvm_current(&mut self, cx: &mut Context<Self>) {
        let source_path = match self.buffer.save() {
            Ok(path) => path.to_path_buf(),
            Err(error) => {
                self.llvm_status = format!("Save before LLVM run failed: {error}");
                cx.notify();
                return;
            }
        };
        self.ensure_lsp(source_path.clone(), self.buffer.text().to_string(), cx);

        let compiler = match lsp::discover_compiler() {
            Ok(compiler) => compiler,
            Err(error) => {
                self.llvm_status = error;
                self.llvm_success = Some(false);
                cx.notify();
                return;
            }
        };
        self.llvm_status = "Compiling with TellC / LLVM AOT…".into();
        self.llvm_stdout.clear();
        self.llvm_stdout_bytes.clear();
        self.llvm_exit_code = None;
        self.llvm_success = None;

        cx.spawn(async move |this, cx| {
            let result = cx
                .background_executor()
                .spawn(async move { compile_and_run_llvm(compiler, source_path) })
                .await;
            let _ = this.update(cx, |view, cx| {
                match result {
                    Ok(run) => {
                        view.llvm_status = run.status;
                        view.llvm_stdout = String::from_utf8_lossy(&run.stdout).into_owned();
                        view.llvm_stdout_bytes = run.stdout;
                        view.llvm_exit_code = run.exit_code;
                        view.llvm_success = Some(run.success);
                        if !run.stderr.is_empty() {
                            if !view.diagnostics.is_empty() {
                                view.diagnostics.push('\n');
                            }
                            view.diagnostics.push_str(&run.stderr);
                        }
                    }
                    Err(error) => {
                        view.llvm_status = format!("TellC AOT failed: {error}");
                        view.llvm_success = Some(false);
                    }
                }
                cx.notify();
            });
        })
        .detach();
        cx.notify();
    }

    fn on_key_down(&mut self, event: &KeyDownEvent, _window: &mut Window, cx: &mut Context<Self>) {
        let key = event.keystroke.key.to_ascii_lowercase();
        let modifiers = &event.keystroke.modifiers;
        if modifiers.control || modifiers.platform {
            match key.as_str() {
                "s" => self.save(),
                "r" => self.run_current(cx),
                _ => return,
            }
            cx.notify();
            return;
        }
        match key.as_str() {
            "backspace" => self.buffer.backspace(),
            "left" => self.buffer.move_left(),
            "right" => self.buffer.move_right(),
            "enter" | "return" => self.buffer.insert("\n"),
            "tab" => self.buffer.insert("    "),
            _ => {
                if modifiers.alt {
                    return;
                }
                if let Some(value) = event.keystroke.key_char.as_deref() {
                    self.buffer.insert(value);
                } else {
                    return;
                }
            }
        }
        self.selected_line = self.buffer.cursor_position().0;
        self.trace.run_success = None;
        self.llvm_success = None;
        if let Some(client) = self.lsp_client.as_ref() {
            if let Err(error) = client.update(self.buffer.text().to_string()) {
                self.lsp_status = error;
            }
        }
        self.status = if self.buffer.is_dirty() {
            format!("{} · unsaved", self.buffer.path().display())
        } else {
            "Ready".into()
        };
        cx.notify();
    }

    fn toolbar_button(
        label: &'static str,
        action: impl Fn(&mut Self, &mut Context<Self>) + 'static,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        div()
            .id(label)
            .px_3()
            .py_2()
            .rounded_md()
            .bg(rgb(0x263449))
            .text_color(rgb(0xe7edf5))
            .cursor_pointer()
            .hover(|style| style.bg(rgb(0x354a65)))
            .child(label)
            .on_mouse_down(MouseButton::Left, cx.listener(move |this, _, _, cx| action(this, cx)))
    }

    fn lens_for_line(&self, line: usize) -> String {
        let Some(event) = self.trace.latest_by_line.get(&line) else {
            return String::new();
        };
        let mut parts = Vec::new();
        if !event.loop_path.is_empty() {
            parts.push(event.loop_path.iter()
                .map(|position| format!("loop#{} iteration {}",position.loop_id,position.iteration))
                .collect::<Vec<_>>().join(" / "));
        } else if let (Some(loop_id),Some(iteration))=(event.loop_id,event.iteration) {
            parts.push(format!("loop#{loop_id} iteration {iteration}"));
        }
        for binding in event.bindings.iter().take(6) {
            let shape = binding.shape.as_ref().map(|shape| {
                let element = shape
                    .element_type
                    .as_deref()
                    .or(shape.value_type.as_deref())
                    .unwrap_or("unknown");
                if shape.kind == "dictionary" {
                    format!(" · {}[{}; values:{}]", shape.kind, shape.length, element)
                } else {
                    format!(" · {}[{}; {}]", shape.kind, shape.length, element)
                }
            }).unwrap_or_default();
            parts.push(format!(
                "{}: {} = {}{}",
                binding.name, binding.value_type, binding.value, shape
            ));
        }
        for change in event.changes.iter().take(4) {
            let before=change.before.as_ref().map(|binding|binding.value.as_str()).unwrap_or("<absent>");
            let after=change.after.as_ref().map(|binding|binding.value.as_str()).unwrap_or("<removed>");
            parts.push(format!("Δ {}: {} → {}",change.name,before,after));
        }
        if let Some(signal) = event.signal.as_deref() {
            parts.push(match event.result.as_deref() {
                Some(result) => format!("{signal} → {result}"),
                None => signal.to_string(),
            });
        }
        parts.join("    ")
    }

    fn timeline_text(&self) -> String {
        let recent: Vec<String> = self.trace.events.iter().rev().take(8).map(|event| {
            let location=event.line.map(|line|format!(" L{line}")).unwrap_or_default();
            let loop_position=if let (Some(id),Some(iteration))=(event.loop_id,event.iteration) {
                format!(" loop#{id}.{iteration}")
            } else { String::new() };
            let delta_count=if event.changes.is_empty(){String::new()}else{format!(" Δ{}",event.changes.len())};
            format!("#{} {}{}{}{}",event.sequence,event.event_type,location,loop_position,delta_count)
        }).collect();
        recent.into_iter().rev().collect::<Vec<_>>().join("   ·   ")
    }

    fn lsp_diagnostics_text(&self) -> String {
        if self.lsp_diagnostics.is_empty() {
            return "No TellC diagnostics (or diagnostics not received yet).".into();
        }
        let lines: Vec<&str> = self.buffer.text().lines().collect();
        self.lsp_diagnostics.iter().map(|diagnostic| {
            let line_index = diagnostic.range.start.line;
            let line = lines.get(line_index).copied().unwrap_or("");
            let column = crate::source_map::utf16_column_to_codepoint_column(
                line,
                diagnostic.range.start.character,
            );
            let severity = match diagnostic.severity {
                Some(1) => "error",
                Some(2) => "warning",
                Some(3) => "info",
                Some(4) => "hint",
                _ => "diagnostic",
            };
            let source = diagnostic.source.as_deref().unwrap_or("tellc");
            format!(
                "{severity} · line {}, col {} · {source}: {}",
                line_index + 1,
                column,
                diagnostic.message
            )
        }).collect::<Vec<_>>().join("\n")
    }

    fn parity_text(&self) -> (String, bool) {
        match (self.trace.run_success, self.llvm_success) {
            (Some(true), Some(true)) if self.trace.stdout.as_bytes() == self.llvm_stdout_bytes.as_slice() => {
                ("Verified output parity · Go and TellC AOT succeeded".into(), true)
            }
            (Some(true), Some(true)) => {
                ("Output mismatch · both engines succeeded".into(), false)
            }
            _ => ("Parity not established · both engines must succeed".into(), false),
        }
    }
}

struct ActiveRun { path: PathBuf, source: String, started_at_unix_ms: u128 }

fn find_race_repository_root(source_path: &PathBuf) -> PathBuf {
    for ancestor in source_path.ancestors() {
        if ancestor.join("conformance").join("core.json").is_file()
            && ancestor.join("conformance").join("runtime-v1.json").is_file()
        {
            return ancestor.to_path_buf();
        }
    }
    env::current_dir().unwrap_or_else(|_| {
        source_path.parent().map(PathBuf::from).unwrap_or_else(|| PathBuf::from("."))
    })
}

fn run_report_process(
    executable: std::ffi::OsString,
    kind: ReportKind,
    path: PathBuf,
) -> Result<ReportOutput, String> {
    let mut command = Command::new(executable);
    command.arg(kind.command_name()).arg("--json");
    match kind {
        ReportKind::Race => {
            command.arg("--conformance").arg("--root").arg(find_race_repository_root(&path));
        }
        ReportKind::JitInspect => {}
        ReportKind::Effects | ReportKind::XRay => {
            command.arg(&path);
        }
    }
    let output = command
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .map_err(|error| format!("could not start tell {}: {error}", kind.command_name()))?;
    let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
    match serde_json::from_slice::<serde_json::Value>(&output.stdout) {
        Ok(document) => Ok(ReportOutput { document, exit_code: output.status.code(), stderr }),
        Err(error) => {
            let detail = if stderr.is_empty() {
                String::from_utf8_lossy(&output.stdout).trim().to_string()
            } else {
                stderr
            };
            if detail.is_empty() {
                Err(format!("tell {} did not emit JSON ({error})", kind.command_name()))
            } else {
                Err(format!("tell {}: {detail}", kind.command_name()))
            }
        }
    }
}

struct EngineRun {
    status: String,
    stdout: Vec<u8>,
    stderr: String,
    exit_code: Option<i32>,
    success: bool,
}

struct TemporaryBuildDirectory {
    path: PathBuf,
}

impl TemporaryBuildDirectory {
    fn create() -> std::io::Result<Self> {
        static NEXT: AtomicU64 = AtomicU64::new(1);
        let id = NEXT.fetch_add(1, Ordering::Relaxed);
        let path = env::temp_dir().join(format!(
            "tell-glassline-{}-{id}",
            std::process::id()
        ));
        fs::create_dir(&path)?;
        Ok(Self { path })
    }
}

impl Drop for TemporaryBuildDirectory {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.path);
    }
}

fn compile_and_run_llvm(compiler: std::ffi::OsString, source: PathBuf) -> Result<EngineRun, String> {
    let directory = TemporaryBuildDirectory::create()
        .map_err(|error| format!("could not create temporary build directory: {error}"))?;
    let executable = directory.path.join(if cfg!(windows) { "tellc-program.exe" } else { "tellc-program" });
    let compilation = Command::new(compiler)
        .arg(&source)
        .arg("-o")
        .arg(&executable)
        .output()
        .map_err(|error| format!("could not start TellC compiler: {error}"))?;
    if !compilation.status.success() {
        let mut stderr = String::from_utf8_lossy(&compilation.stderr).into_owned();
        if !compilation.stdout.is_empty() {
            stderr.push_str(&String::from_utf8_lossy(&compilation.stdout));
        }
        return Ok(EngineRun {
            status: format!("TellC compile failed · exit {:?}", compilation.status.code()),
            stdout: Vec::new(),
            stderr,
            exit_code: compilation.status.code(),
            success: false,
        });
    }

    let execution = Command::new(&executable)
        .output()
        .map_err(|error| format!("TellC produced an executable that could not start: {error}"))?;
    let success = execution.status.success();
    let status = if success {
        format!("TellC AOT finished · exit {:?}", execution.status.code())
    } else {
        format!("TellC program failed · exit {:?}", execution.status.code())
    };
    Ok(EngineRun {
        status,
        stdout: execution.stdout,
        stderr: String::from_utf8_lossy(&execution.stderr).into_owned(),
        exit_code: execution.status.code(),
        success,
    })
}

fn run_trace_process(
    executable: std::ffi::OsString,
    path: PathBuf,
    sender: async_channel::Sender<TraceMessage>,
) {
    let mut command = Command::new(executable);
    command
        .arg("trace")
        .arg("--jsonl")
        .arg(&path)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let mut child = match command.spawn() {
        Ok(child) => child,
        Err(error) => {
            let _ = sender.send_blocking(TraceMessage::Finished {
                exit_code: None,
                stderr: format!(
                    "Could not start the Go runtime: {error}. Set TELL_NATIVE_EXECUTABLE or put tell on PATH."
                ),
            });
            return;
        }
    };
    let Some(mut stdout) = child.stdout.take() else {
        let _ = sender.send_blocking(TraceMessage::Finished {
            exit_code: None,
            stderr: "The Go runtime did not provide a stdout pipe.".into(),
        });
        return;
    };
    let Some(mut stderr) = child.stderr.take() else {
        let _ = sender.send_blocking(TraceMessage::Finished {
            exit_code: None,
            stderr: "The Go runtime did not provide a stderr pipe.".into(),
        });
        return;
    };

    let stderr_reader = thread::spawn(move || {
        let mut contents = String::new();
        let _ = stderr.read_to_string(&mut contents);
        contents
    });

    let event_sender = sender.clone();
    let stdout_reader = thread::spawn(move || {
        let mut decoder = JsonlDecoder::default();
        let mut chunk = [0_u8; 8192];
        loop {
            let count = match stdout.read(&mut chunk) {
                Ok(0) => break,
                Ok(count) => count,
                Err(error) => {
                    let _ = event_sender.send_blocking(TraceMessage::ReaderError(format!(
                        "Could not read trace output: {error}"
                    )));
                    return;
                }
            };
            match decoder.push(&chunk[..count]) {
                Ok(events) => {
                    for event in events {
                        if event_sender.send_blocking(TraceMessage::Event(event)).is_err() {
                            return;
                        }
                    }
                }
                Err(error) => {
                    let _ = event_sender.send_blocking(TraceMessage::ReaderError(error));
                    return;
                }
            }
        }
        match decoder.finish() {
            Ok(Some(event)) => {
                let _ = event_sender.send_blocking(TraceMessage::Event(event));
            }
            Ok(None) => {}
            Err(error) => {
                let _ = event_sender.send_blocking(TraceMessage::ReaderError(error));
            }
        }
    });

    let process_status = child.wait().ok();
    let _ = stdout_reader.join();
    let stderr_text = stderr_reader.join().unwrap_or_else(|_| {
        "The stderr reader thread terminated unexpectedly.".into()
    });
    let exit_code = process_status.and_then(|status| status.code());
    let _ = sender.send_blocking(TraceMessage::Finished {
        exit_code,
        stderr: stderr_text,
    });
}

impl Render for Studio {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let save = Self::toolbar_button("Save", |this, cx| { this.save(); cx.notify(); }, cx);
        let run = Self::toolbar_button("Run Trace", |this, cx| this.run_current(cx), cx);
        let run_llvm = Self::toolbar_button("Run LLVM", |this, cx| this.run_llvm_current(cx), cx);
        let rewind_older = Self::toolbar_button("Rewind ←", |this, cx| this.rewind_older(cx), cx);
        let rewind_newer = Self::toolbar_button("Rewind →", |this, cx| this.rewind_newer(cx), cx);
        let effects_report = Self::toolbar_button("Effects", |this, cx| this.run_effects_report(cx), cx);
        let jit_report = Self::toolbar_button("JIT Inspect", |this, cx| this.run_jit_report(cx), cx);
        let xray_report = Self::toolbar_button("X-Ray", |this, cx| this.run_xray_report(cx), cx);
        let race_report = Self::toolbar_button("Race Engines", |this, cx| this.run_race_report(cx), cx);
        let file_name = self.buffer.path().display().to_string();
        let editor_text = self.buffer.editor_text();
        let mut editor_rows = div().flex().flex_col().gap_1();
        for (index, line) in editor_text.split('\n').enumerate() {
            let line_number = index + 1;
            let is_error = self.trace.error_line == Some(line_number);
            let is_selected = self.selected_line == line_number;
            let mut row = div().flex().items_center().gap_2().px_2().py_1();
            if is_error {
                row = row.bg(rgb(0x4a252b));
            } else if is_selected {
                row = row.bg(rgb(0x22364d));
            }
            row = row
                .child(
                    div()
                        .w(px(38.))
                        .text_color(if is_error { rgb(0xff8a8a) } else { rgb(0x72839a) })
                        .child(format!("{line_number:>3}")),
                )
                .child(div().flex_1().child(line.to_string()));
            let lens = self.lens_for_line(line_number);
            if !lens.is_empty() {
                row = row.child(
                    div()
                        .text_xs()
                        .text_color(rgb(0x8fd4b2))
                        .child(lens),
                );
            }
            let footprint = self.reports.effects_for_line(line_number);
            if !footprint.is_empty() {
                row = row.child(
                    div().px_2().py_1().rounded_md().bg(rgb(0x4a3926))
                        .text_xs().text_color(rgb(0xf1c38d)).child(footprint)
                );
            }
            editor_rows = editor_rows.child(row);
        }

        let stdout = if self.trace.stdout.is_empty() {
            "Program stdout appears here.".to_string()
        } else {
            self.trace.stdout.clone()
        };
        let timeline = if self.trace.events.is_empty() {
            "Execution timeline appears here.".to_string()
        } else {
            self.timeline_text()
        };
        let diagnostics = if self.diagnostics.is_empty() {
            "No runtime process diagnostics.".to_string()
        } else {
            self.diagnostics.clone()
        };
        let lsp_diagnostics = self.lsp_diagnostics_text();
        let (parity, parity_match) = self.parity_text();

        div().id("tell-studio").size_full().flex().flex_col().gap_3().p_4()
            .bg(rgb(0x101722)).text_color(rgb(0xe7edf5))
            .child(
                div().flex().items_center().justify_between()
                    .child(div().flex().flex_col().gap_1()
                        .child(div().text_xl().font_weight(gpui::FontWeight::BOLD).child("Tell Studio · Glassline"))
                        .child(div().text_sm().text_color(rgb(0x9aa9bd)).child(file_name)))
                    .child(div().flex().gap_2().child(save).child(run).child(run_llvm).child(rewind_older).child(rewind_newer))
            )
            .child(
                div().flex_1().min_h(px(280.)).p_2().rounded_md()
                    .border_1().border_color(rgb(0x35465b)).bg(rgb(0x172231))
                    .track_focus(&self.focus_handle)
                    .on_key_down(cx.listener(Self::on_key_down))
                    .on_mouse_down(MouseButton::Left, cx.listener(|this, _, window, cx| { window.focus(&this.focus_handle, cx); }))
                    .child(editor_rows)
            )
            .child(div().h(px(24.)).text_sm().text_color(rgb(0xa5b5c8)).child(self.status.clone()))
            .child(div().h(px(96.)).p_3().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x8fd4b2)).child("GO INTERPRETER · PROGRAM STDOUT"))
                .child(stdout))
            .child(div().h(px(72.)).p_3().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x9aa9bd)).child("TELL-C / LLVM AOT OUTPUT"))
                .child(self.llvm_status.clone())
                .child(format!("Exit: {:?}", self.llvm_exit_code))
                .child(self.llvm_stdout.clone()))
            .child(div().h(px(28.)).px_2().py_1().rounded_md().bg(rgb(0x0c121b))
                .text_sm()
                .text_color(if parity_match { rgb(0x8fd4b2) } else { rgb(0xa5b5c8) })
                .child(parity))
            .child(div().h(px(52.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x9aa9bd)).child("EXECUTION TIMELINE"))
                .child(div().text_xs().child(timeline)))
            .child(div().h(px(82.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x35465b)).bg(rgb(0x172231))
                .child(div().text_xs().text_color(rgb(0xbac8d8)).child("RUN REWIND · PERSISTED HISTORY / STATEMENT DIFF"))
                .child(div().text_sm().child(self.history.panel_text())))
            .child(div().flex().gap_2().child(effects_report).child(jit_report).child(xray_report).child(race_report))
            .child(div().h(px(74.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x35465b)).bg(rgb(0x172231))
                .child(div().text_xs().text_color(rgb(0xe9ae77)).child("FAILURE FOOTPRINT · EFFECTS"))
                .child(div().text_sm().child(self.reports.effects_panel_text())))
            .child(div().h(px(74.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x35465b)).bg(rgb(0x172231))
                .child(div().text_xs().text_color(rgb(0xbac8d8)).child("ADAPTIVE JIT · FUNCTION TIERS"))
                .child(div().text_sm().child(self.reports.jit_panel_text())))
            .child(div().h(px(92.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x35465b)).bg(rgb(0x172231))
                .child(div().text_xs().text_color(rgb(0xbac8d8)).child("FOREIGN SIGNATURE INSPECTOR · ALIAS.MEMBER"))
                .child(div().text_sm().child(self.reports.xray_panel_text())))
            .child(if self.reports.race_drawer_open {
                div().h(px(112.)).p_2().rounded_md().border_1()
                    .border_color(rgb(0x9f8460)).bg(rgb(0x26231d))
                    .child(div().text_xs().text_color(rgb(0xe9c38f)).child("RACE ENGINES · CONFORMANCE LEADERBOARD"))
                    .child(div().text_sm().child(self.reports.race_panel_text()))
            } else {
                div().h(px(24.)).text_xs().text_color(rgb(0x9aa9bd)).child("Race leaderboard closed · select Race Engines to run and open")
            })
            .child(div().h(px(92.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x9aa9bd)).child(self.lsp_status.clone()))
                .child(div().text_xs().child(lsp_diagnostics))
                .child(div().text_xs().text_color(rgb(0xffa5a5)).child(diagnostics)))
    }
}

fn main() {
    let source_path = env::args_os().nth(1).map(PathBuf::from);
    application().run(move |cx: &mut App| {
        let bounds = Bounds::centered(None, size(px(1100.), px(760.)), cx);
        let source_path = source_path.clone();
        cx.open_window(
            WindowOptions { window_bounds: Some(WindowBounds::Windowed(bounds)), ..Default::default() },
            |window, cx| cx.new(|cx| Studio::new(window, cx, source_path.clone())),
        )
        .expect("failed to open Tell Studio window");
        cx.activate(true);
    });
}
