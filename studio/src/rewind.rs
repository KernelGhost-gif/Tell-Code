use crate::trace::TraceEvent;
use serde::{Deserialize, Serialize};
use std::{
    collections::BTreeMap,
    env, fs,
    path::{Path, PathBuf},
    sync::atomic::{AtomicU64, Ordering},
    time::{SystemTime, UNIX_EPOCH},
};

const MAX_HISTORY_RUNS: usize = 40;
const MAX_HISTORY_BYTES: usize = 24 * 1024 * 1024;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RunRecord {
    pub id: String,
    pub source_path: String,
    pub source_hash: String,
    pub source: String,
    pub started_at_unix_ms: u128,
    pub finished_at_unix_ms: u128,
    pub exit_code: Option<i32>,
    pub success: bool,
    pub stdout: String,
    pub events: Vec<TraceEvent>,
}

impl RunRecord {
    pub fn now_unix_ms() -> u128 {
        SystemTime::now().duration_since(UNIX_EPOCH).unwrap_or_default().as_millis()
    }

    pub fn new(
        path: PathBuf, source: String, events: Vec<TraceEvent>, stdout: String,
        exit_code: Option<i32>, success: bool, started_at_unix_ms: u128,
    ) -> Self {
        static NEXT_ID: AtomicU64 = AtomicU64::new(1);
        let source_path = path_key(&path);
        let source_hash = source_hash(&source);
        let id = format!("{:x}-{:x}-{:x}", started_at_unix_ms, std::process::id(),
            NEXT_ID.fetch_add(1, Ordering::Relaxed));
        Self {
            id, source_path, source_hash, source, started_at_unix_ms,
            finished_at_unix_ms: Self::now_unix_ms(), exit_code, success, stdout, events,
        }
    }

    pub fn statement_count(&self) -> usize {
        self.events.iter().filter(|event| event.event_type == "statement").count()
    }
}

pub struct RunHistory {
    records: Vec<RunRecord>,
    source_path: String,
    selected_visible: Option<usize>,
    storage_file: Option<PathBuf>,
    storage_error: Option<String>,
}

impl RunHistory {
    pub fn load_for_source(path: &Path) -> Self {
        let source_path = path_key(path);
        let storage_file = history_file_path();
        let mut records = Vec::new();
        let mut storage_error = None;
        if let Some(file) = storage_file.as_ref() {
            match fs::read_to_string(file) {
                Ok(contents) => {
                    for (line_number, line) in contents.lines().enumerate() {
                        if line.trim().is_empty() { continue; }
                        match serde_json::from_str::<RunRecord>(line) {
                            Ok(record) => records.push(record),
                            Err(error) => storage_error = Some(format!(
                                "ignored invalid history record at line {}: {error}", line_number + 1
                            )),
                        }
                    }
                }
                Err(error) if error.kind() == std::io::ErrorKind::NotFound => {}
                Err(error) => storage_error = Some(format!("could not read run history: {error}")),
            }
        } else {
            storage_error = Some("history disabled: set TELL_STUDIO_DATA_DIR or a home data directory".into());
        }
        if records.len() > MAX_HISTORY_RUNS {
            let remove = records.len() - MAX_HISTORY_RUNS;
            records.drain(..remove);
        }
        let mut history = Self {
            records, source_path, selected_visible: None, storage_file, storage_error,
        };
        let count = history.visible_indices().len();
        history.selected_visible = count.checked_sub(1);
        history
    }

    pub fn record(&mut self, record: RunRecord) -> Result<(), String> {
        self.records.push(record);
        if self.records.len() > MAX_HISTORY_RUNS {
            let remove = self.records.len() - MAX_HISTORY_RUNS;
            self.records.drain(..remove);
        }
        self.persist()?;
        self.selected_visible = self.visible_indices().len().checked_sub(1);
        Ok(())
    }

    pub fn select_older(&mut self) -> Option<&RunRecord> {
        let count = self.visible_indices().len();
        if count == 0 { return None; }
        let selected = self.selected_visible.unwrap_or(count - 1);
        self.selected_visible = Some(selected.saturating_sub(1));
        self.selected()
    }

    pub fn select_newer(&mut self) -> Option<&RunRecord> {
        let count = self.visible_indices().len();
        if count == 0 { return None; }
        let selected = self.selected_visible.unwrap_or(count - 1);
        self.selected_visible = Some((selected + 1).min(count - 1));
        self.selected()
    }

    pub fn select_latest(&mut self) -> Option<&RunRecord> {
        self.selected_visible = self.visible_indices().len().checked_sub(1);
        self.selected()
    }

    pub fn selected(&self) -> Option<&RunRecord> {
        let visible = self.visible_indices();
        let index = *visible.get(self.selected_visible?)?;
        self.records.get(index)
    }

    pub fn panel_text(&self) -> String {
        let visible = self.visible_indices();
        if visible.is_empty() {
            return self.storage_error.as_ref()
                .map(|error| format!("No saved runs yet · {error}"))
                .unwrap_or_else(|| "No saved runs yet · run this file to create a rewind point".into());
        }
        let selected_index = self.selected_visible.unwrap_or(visible.len() - 1).min(visible.len() - 1);
        let selected = &self.records[visible[selected_index]];
        let status = if selected.success { "PASS" } else { "FAILED" };
        let mut summary = format!("{} / {} · {} · {} statements · source {}",
            selected_index + 1, visible.len(), status, selected.statement_count(), selected.source_hash);
        if selected_index > 0 {
            let previous = &self.records[visible[selected_index - 1]];
            summary.push_str(" · ");
            summary.push_str(&compare_runs(previous, selected));
        } else {
            summary.push_str(" · baseline run");
        }
        if let Some(error) = self.storage_error.as_deref() {
            summary.push_str(" · history warning: ");
            summary.push_str(error);
        }
        summary
    }

    fn visible_indices(&self) -> Vec<usize> {
        self.records.iter().enumerate()
            .filter_map(|(index, record)| (record.source_path == self.source_path).then_some(index))
            .collect()
    }

    fn persist(&mut self) -> Result<(), String> {
        let file = self.storage_file.as_ref()
            .ok_or_else(|| self.storage_error.clone().unwrap_or_else(|| "no history directory".into()))?;
        let parent = file.parent().ok_or_else(|| "history path has no parent directory".to_string())?;
        fs::create_dir_all(parent).map_err(|error| format!("could not create history directory: {error}"))?;

        let mut lines = Vec::new();
        let mut total_bytes = 0usize;
        for record in self.records.iter().rev() {
            let line = serde_json::to_string(record)
                .map_err(|error| format!("could not encode run history: {error}"))?;
            total_bytes = total_bytes.saturating_add(line.len() + 1);
            if total_bytes > MAX_HISTORY_BYTES && !lines.is_empty() { break; }
            lines.push(line);
        }
        lines.reverse();
        let mut contents = lines.join("\n");
        if !contents.is_empty() { contents.push('\n'); }
        let temporary = file.with_extension("jsonl.tmp");
        fs::write(&temporary, contents).map_err(|error| format!("could not write run history: {error}"))?;
        if file.exists() {
            fs::remove_file(file).map_err(|error| format!("could not replace run history: {error}"))?;
        }
        fs::rename(&temporary, file).map_err(|error| format!("could not commit run history: {error}"))?;
        self.storage_error = None;
        Ok(())
    }
}

fn history_file_path() -> Option<PathBuf> {
    if let Some(directory) = env::var_os("TELL_STUDIO_DATA_DIR") {
        return Some(PathBuf::from(directory).join("run-history.jsonl"));
    }
    if cfg!(windows) {
        return env::var_os("APPDATA").map(PathBuf::from)
            .map(|path| path.join("TellStudio").join("run-history.jsonl"));
    }
    if cfg!(target_os = "macos") {
        return env::var_os("HOME").map(PathBuf::from)
            .map(|path| path.join("Library/Application Support/TellStudio/run-history.jsonl"));
    }
    if let Some(directory) = env::var_os("XDG_DATA_HOME") {
        return Some(PathBuf::from(directory).join("tell-studio/run-history.jsonl"));
    }
    env::var_os("HOME").map(PathBuf::from)
        .map(|path| path.join(".local/share/tell-studio/run-history.jsonl"))
}

fn path_key(path: &Path) -> String {
    path.canonicalize().unwrap_or_else(|_| path.to_path_buf()).to_string_lossy().into_owned()
}

pub fn source_hash(source: &str) -> String {
    let mut hash = 0xcbf29ce484222325u64;
    for byte in source.as_bytes() {
        hash ^= u64::from(*byte);
        hash = hash.wrapping_mul(0x100000001b3);
    }
    format!("{hash:016x}")
}

fn event_key(event: &TraceEvent, occurrence: usize) -> String {
    let kind = event.kind.as_deref().unwrap_or("statement");
    let source = event.source.as_deref().unwrap_or("");
    let path = if !event.loop_path.is_empty() {
        event.loop_path.iter().map(|position| format!("{}:{}",position.loop_id,position.iteration))
            .collect::<Vec<_>>().join(">")
    } else if let (Some(loop_id),Some(iteration))=(event.loop_id,event.iteration) {
        format!("{loop_id}:{iteration}")
    } else { String::new() };
    if path.is_empty() { format!("{kind}|{source}|occurrence:{occurrence}") }
    else { format!("{kind}|{source}|loop-path:{path}|occurrence:{occurrence}") }
}

fn statement_map<'a>(events: &'a [TraceEvent]) -> BTreeMap<String, &'a TraceEvent> {
    let mut occurrences = BTreeMap::<String, usize>::new();
    let mut statements = BTreeMap::new();
    for event in events.iter().filter(|event| event.event_type == "statement") {
        let base = format!("{}|{}", event.kind.as_deref().unwrap_or("statement"),
            event.source.as_deref().unwrap_or(""));
        let occurrence = occurrences.entry(base).or_insert(0);
        *occurrence += 1;
        statements.insert(event_key(event, *occurrence), event);
    }
    statements
}

fn event_value(event: &TraceEvent) -> String {
    serde_json::to_string(&(&event.bindings, &event.changes, &event.signal, &event.result, &event.error))
        .unwrap_or_default()
}

fn short_text(value: &str, max_chars: usize) -> String {
    let mut shortened: String = value.chars().take(max_chars).collect();
    if value.chars().count() > max_chars { shortened.push('…'); }
    shortened
}

fn binding_summary(event: &TraceEvent) -> String {
    let values = event.bindings.iter().take(3)
        .map(|binding| format!("{}={}", binding.name, short_text(&binding.value, 28)))
        .collect::<Vec<_>>();
    if values.is_empty() { "no bindings".into() } else { values.join(", ") }
}

fn statement_detail(status: &str, event: &TraceEvent, previous: Option<&TraceEvent>) -> String {
    let line = event.line.map(|line| format!("L{line}")).unwrap_or_else(|| "L?".into());
    let kind = event.kind.as_deref().unwrap_or("statement");
    let source = short_text(event.source.as_deref().unwrap_or(""), 54);
    let mut detail = format!("{status} {line} {kind}: {source}");
    if !event.loop_path.is_empty() {
        let path = event.loop_path.iter()
            .map(|position| format!("{}:{}", position.loop_id, position.iteration))
            .collect::<Vec<_>>()
            .join(" > ");
        detail.push_str(&format!(" · loop path {path}"));
    } else if let (Some(loop_id), Some(iteration)) = (event.loop_id, event.iteration) {
        detail.push_str(&format!(" · loop {loop_id} iteration {iteration}"));
    }
    if let Some(before) = previous {
        detail.push_str(&format!(" · [{} → {}]", binding_summary(before), binding_summary(event)));
    } else if status == "added" {
        detail.push_str(&format!(" · [{}]", binding_summary(event)));
    }
    detail
}

/// Compare statement source occurrences across runs. Explicit runtime loop coordinates
/// are shown when supplied; legacy traces are never relabelled as loop iterations.
pub fn compare_runs(previous: &RunRecord, current: &RunRecord) -> String {
    let before = statement_map(&previous.events);
    let after = statement_map(&current.events);
    let mut added = 0usize;
    let mut removed = 0usize;
    let mut changed = 0usize;
    let mut unchanged = 0usize;
    let mut details = Vec::new();

    for (key, event) in &after {
        match before.get(key) {
            None => {
                added += 1;
                details.push(statement_detail("added", event, None));
            }
            Some(old) if event_value(old) == event_value(event) => unchanged += 1,
            Some(old) => {
                changed += 1;
                details.push(statement_detail("changed", event, Some(old)));
            }
        }
    }
    for (key, event) in &before {
        if !after.contains_key(key) {
            removed += 1;
            details.push(statement_detail("removed", event, None));
        }
    }

    let output = if previous.stdout == current.stdout { "stdout same" } else { "stdout changed" };
    let mut summary = format!(
        "Δ statements: {changed} changed · {added} added · {removed} removed · {unchanged} same · {output}"
    );
    if !details.is_empty() {
        summary.push_str(" · ");
        summary.push_str(&details.into_iter().take(4).collect::<Vec<_>>().join(" | "));
    }
    summary
}

#[cfg(test)]
mod tests {
    use super::{compare_runs, source_hash, RunRecord};
    use crate::trace::{TraceBinding, TraceEvent};
    use std::path::PathBuf;

    fn statement(source: &str, value: &str, sequence: u64) -> TraceEvent {
        TraceEvent {
            version: 1, event_type: "statement".into(), sequence,
            filename: Some("demo.tell".into()), line: Some(1), column: Some(1),
            kind: Some("assignment".into()), source: Some(source.into()),
            bindings: vec![TraceBinding {
                name: "total".into(), value_type: "number".into(), value: value.into(),
                fingerprint: Some(value.into()), shape: None,
            }],
            changes: Vec::new(), loop_path: Vec::new(),
            text: None, error: None, error_kind: None, signal: None, result: None,
            limit: None, success: None, loop_id: None, iteration: None,
        }
    }

    fn run(source: &str, value: &str) -> RunRecord {
        RunRecord::new(PathBuf::from("demo.tell"), source.into(),
            vec![statement(source, value, 1)], String::new(), Some(0), true, 1)
    }

    #[test]
    fn source_hash_is_stable_and_content_sensitive() {
        assert_eq!(source_hash("Let total be 1."), source_hash("Let total be 1."));
        assert_ne!(source_hash("Let total be 1."), source_hash("Let total be 2."));
    }

    #[test]
    fn comparison_detects_statement_binding_changes() {
        let before = run("Set total to 1.", "1");
        let after = run("Set total to 1.", "2");
        let delta = compare_runs(&before, &after);
        assert!(delta.contains("1 changed"), "{delta}");
    }

    #[test]
    fn comparison_counts_new_statement_occurrences() {
        let before = run("Set total to 1.", "1");
        let mut after = run("Set total to 1.", "1");
        after.source.push_str("\nAsk total.");
        after.source_hash = source_hash(&after.source);
        after.events.push(statement("Ask total.", "1", 2));
        let delta = compare_runs(&before, &after);
        assert!(delta.contains("1 added"), "{delta}");
        assert!(delta.contains("added L1 assignment: Ask total."), "{delta}");
    }

    #[test]
    fn comparison_uses_complete_nested_loop_path() {
        let mut before = run("Set total to item.", "0");
        let mut after = run("Set total to item.", "0");
        let mut first = statement("Set total to item.", "1", 1);
        first.loop_path = vec![
            crate::trace::TraceLoopPosition { loop_id: 1, iteration: 1 },
            crate::trace::TraceLoopPosition { loop_id: 2, iteration: 1 },
        ];
        let mut second = statement("Set total to item.", "2", 2);
        second.loop_path = vec![
            crate::trace::TraceLoopPosition { loop_id: 1, iteration: 2 },
            crate::trace::TraceLoopPosition { loop_id: 2, iteration: 1 },
        ];
        before.events = vec![first.clone(), second.clone()];
        after.events = vec![first, second];
        after.events[1].bindings[0].value = "3".into();
        after.events[1].bindings[0].fingerprint = Some("3".into());
        let delta = compare_runs(&before, &after);
        assert!(delta.contains("1 changed"), "{delta}");
        assert!(delta.contains("loop path 1:2 > 2:1"), "{delta}");
    }

    #[test]
    fn comparison_reports_explicit_loop_iteration_and_binding_delta() {
        let mut before = run("Set total to item.", "10");
        let mut after = run("Set total to item.", "11");
        let first = statement("Set total to item.", "10", 1);
        let second_before = statement("Set total to item.", "20", 2);
        let first_after = statement("Set total to item.", "10", 1);
        let second_after = statement("Set total to item.", "21", 2);
        before.events = vec![with_loop(first, 7, 1), with_loop(second_before, 7, 2)];
        after.events = vec![with_loop(first_after, 7, 1), with_loop(second_after, 7, 2)];
        let delta = compare_runs(&before, &after);
        assert!(delta.contains("1 changed"), "{delta}");
        assert!(delta.contains("loop 7 iteration 2"), "{delta}");
        assert!(delta.contains("total=20 → total=21"), "{delta}");
    }

    fn with_loop(mut event: TraceEvent, loop_id: u64, iteration: u64) -> TraceEvent {
        event.loop_id = Some(loop_id);
        event.iteration = Some(iteration);
        event
    }
}
