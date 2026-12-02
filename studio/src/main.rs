mod buffer;
mod source_map;
mod trace;

use buffer::SourceBuffer;
use gpui::{
    div, px, rgb, size, App, Bounds, Context, FocusHandle, KeyDownEvent, Render, Window,
    WindowBounds, WindowOptions, prelude::*,
};
use gpui_platform::application;
use std::{
    env,
    io::Read,
    path::PathBuf,
    process::{Command, Stdio},
    thread,
};
use trace::{JsonlDecoder, TraceMessage, TraceState};

struct Studio {
    focus_handle: FocusHandle,
    buffer: SourceBuffer,
    status: String,
    diagnostics: String,
    trace: TraceState,
    selected_line: usize,
}

impl Studio {
    fn new(_window: &mut Window, cx: &mut Context<Self>, source_path: Option<PathBuf>) -> Self {
        match SourceBuffer::new(source_path) {
            Ok(buffer) => {
                let selected_line = buffer.cursor_position().0;
                Self {
                    focus_handle: cx.focus_handle(),
                    buffer,
                    status: "Ready · Ctrl/⌘+S to save · Ctrl/⌘+R to trace".into(),
                    diagnostics: String::new(),
                    trace: TraceState::default(),
                    selected_line,
                }
            }
            Err(error) => Self {
                focus_handle: cx.focus_handle(),
                buffer: SourceBuffer::new(None).expect("create an empty Tell buffer"),
                status: format!("Could not open file: {error}"),
                diagnostics: String::new(),
                trace: TraceState::default(),
                selected_line: 1,
            },
        }
    }

    fn save(&mut self) {
        match self.buffer.save() {
            Ok(path) => self.status = format!("Saved {}", path.display()),
            Err(error) => self.status = format!("Save failed: {error}"),
        }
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
        let executable = env::var_os("TELL_NATIVE_EXECUTABLE").unwrap_or_else(|| "tell".into());
        self.status = format!("Tracing {}", path.display());
        self.trace.clear();
        self.diagnostics.clear();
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
            .on_click(cx.listener(move |this, _, _, cx| action(this, cx)))
    }

    fn lens_for_line(&self, line: usize) -> String {
        let Some(event) = self.trace.latest_by_line.get(&line) else {
            return String::new();
        };
        let mut parts = Vec::new();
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
        if let Some(signal) = event.signal.as_deref() {
            parts.push(match event.result.as_deref() {
                Some(result) => format!("{signal} → {result}"),
                None => signal.to_string(),
            });
        }
        parts.join("    ")
    }

    fn timeline_text(&self) -> String {
        let recent: Vec<String> = self
            .trace
            .events
            .iter()
            .rev()
            .take(8)
            .map(|event| {
                let location = event
                    .line
                    .map(|line| format!(" L{line}"))
                    .unwrap_or_default();
                format!("#{} {}{}", event.sequence, event.event_type, location)
            })
            .collect();
        recent.into_iter().rev().collect::<Vec<_>>().join("   ·   ")
    }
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
            "No process diagnostics.".to_string()
        } else {
            self.diagnostics.clone()
        };

        div().id("tell-studio").size_full().flex().flex_col().gap_3().p_4()
            .bg(rgb(0x101722)).text_color(rgb(0xe7edf5))
            .child(
                div().flex().items_center().justify_between()
                    .child(div().flex().flex_col().gap_1()
                        .child(div().text_xl().font_weight(gpui::FontWeight::BOLD).child("Tell Studio · Glassline"))
                        .child(div().text_sm().text_color(rgb(0x9aa9bd)).child(file_name)))
                    .child(div().flex().gap_2().child(save).child(run))
            )
            .child(
                div().flex_1().min_h(px(280.)).p_2().rounded_md()
                    .border_1().border_color(rgb(0x35465b)).bg(rgb(0x172231))
                    .track_focus(&self.focus_handle)
                    .on_key_down(cx.listener(Self::on_key_down))
                    .on_click(cx.listener(|this, _, window, cx| { window.focus(&this.focus_handle, cx); }))
                    .child(editor_rows)
            )
            .child(div().h(px(24.)).text_sm().text_color(rgb(0xa5b5c8)).child(self.status.clone()))
            .child(div().h(px(96.)).p_3().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x8fd4b2)).child("PROGRAM STDOUT"))
                .child(stdout))
            .child(div().h(px(52.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0x9aa9bd)).child("EXECUTION TIMELINE"))
                .child(div().text_xs().child(timeline)))
            .child(div().h(px(52.)).p_2().rounded_md().border_1()
                .border_color(rgb(0x263449)).bg(rgb(0x0c121b))
                .child(div().text_xs().text_color(rgb(0xffa5a5)).child("DIAGNOSTICS"))
                .child(div().text_xs().child(diagnostics)))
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
