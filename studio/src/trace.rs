use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, VecDeque};

const MAX_TRACE_EVENTS: usize = 5_000;
const MAX_STDOUT_BYTES: usize = 256 * 1024;
const STDOUT_TRUNCATION_MARKER: &str = "… earlier output omitted …\n";

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TraceEvent {
    #[serde(rename = "v")]
    pub version: u32,
    #[serde(rename = "type")]
    pub event_type: String,
    #[serde(rename = "seq")]
    pub sequence: u64,
    pub filename: Option<String>,
    pub line: Option<usize>,
    pub column: Option<usize>,
    #[serde(rename = "kind")]
    pub kind: Option<String>,
    #[serde(rename = "source")]
    pub source: Option<String>,
    #[serde(default)]
    pub bindings: Vec<TraceBinding>,
    #[serde(default)]
    pub changes: Vec<TraceBindingChange>,
    #[serde(default)]
    pub loop_path: Vec<TraceLoopPosition>,
    pub text: Option<String>,
    pub error: Option<String>,
    pub error_kind: Option<String>,
    pub signal: Option<String>,
    pub result: Option<String>,
    pub limit: Option<usize>,
    pub success: Option<bool>,
    /// Explicit runtime loop identity; absent in legacy trace streams.
    #[serde(default)]
    pub loop_id: Option<u64>,
    /// One-based iteration in loop_id; not derived from source-line repetition.
    #[serde(default)]
    pub iteration: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TraceBinding {
    pub name: String,
    #[serde(rename = "type")]
    pub value_type: String,
    pub value: String,
    #[serde(default)]
    pub fingerprint: Option<String>,
    pub shape: Option<TraceShape>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TraceBindingChange {
    pub name: String,
    #[serde(rename = "kind")]
    pub change_kind: String,
    pub before: Option<TraceBinding>,
    pub after: Option<TraceBinding>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TraceLoopPosition {
    pub loop_id: u64,
    pub iteration: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TraceShape {
    pub kind: String,
    pub length: usize,
    pub element_type: Option<String>,
    pub key_type: Option<String>,
    pub value_type: Option<String>,
}

#[derive(Default)]
pub struct TraceState {
    pub events: VecDeque<TraceEvent>,
    pub latest_by_line: BTreeMap<usize, TraceEvent>,
    pub stdout: String,
    pub error_line: Option<usize>,
    pub run_success: Option<bool>,
}

impl TraceState {
    pub fn clear(&mut self) {
        *self = Self::default();
    }

    pub fn apply(&mut self, event: TraceEvent) {
        match event.event_type.as_str() {
            "run.started" => self.run_success = None,
            "run.finished" => self.run_success = event.success,
            "statement" => {
                if let Some(line) = event.line {
                    self.latest_by_line.insert(line, event.clone());
                }
            }
            "stdout" => {
                if let Some(text) = event.text.as_deref() {
                    self.stdout.push_str(text);
                    self.trim_stdout();
                }
            }
            "run.error" => {
                self.error_line = event.line.filter(|line| *line > 0);
            }
            _ => {}
        }
        self.events.push_back(event);
        while self.events.len() > MAX_TRACE_EVENTS {
            self.events.pop_front();
        }
    }

    fn trim_stdout(&mut self) {
        if self.stdout.len() <= MAX_STDOUT_BYTES {
            return;
        }
        let keep_bytes = MAX_STDOUT_BYTES - STDOUT_TRUNCATION_MARKER.len();
        let excess = self.stdout.len().saturating_sub(keep_bytes);
        let drain_to = self
            .stdout
            .char_indices()
            .find_map(|(offset, _)| (offset >= excess).then_some(offset))
            .unwrap_or(self.stdout.len());
        self.stdout.drain(..drain_to);
        self.stdout.insert_str(0, STDOUT_TRUNCATION_MARKER);
    }
}

#[derive(Default)]
pub struct JsonlDecoder {
    buffer: Vec<u8>,
}

impl JsonlDecoder {
    /// Add an arbitrary byte chunk and return every complete JSONL event.
    /// UTF-8 sequences may cross chunk boundaries; decoding occurs only after
    /// a complete newline-delimited record has been assembled.
    pub fn push(&mut self, bytes: &[u8]) -> Result<Vec<TraceEvent>, String> {
        self.buffer.extend_from_slice(bytes);
        let mut events = Vec::new();
        let mut consumed = 0;
        while let Some(relative_end) = self.buffer[consumed..].iter().position(|byte| *byte == b'\n') {
            let end = consumed + relative_end;
            let line = &self.buffer[consumed..end];
            if !line.iter().all(u8::is_ascii_whitespace) {
                let event = serde_json::from_slice::<TraceEvent>(line)
                    .map_err(|error| format!("invalid trace JSONL event: {error}"))?;
                events.push(event);
            }
            consumed = end + 1;
        }
        if consumed > 0 {
            self.buffer.drain(..consumed);
        }
        Ok(events)
    }

    /// Decode the final record when the producer closed without a trailing LF.
    pub fn finish(&mut self) -> Result<Option<TraceEvent>, String> {
        if self.buffer.iter().all(u8::is_ascii_whitespace) {
            self.buffer.clear();
            return Ok(None);
        }
        let event = serde_json::from_slice::<TraceEvent>(&self.buffer)
            .map_err(|error| format!("invalid final trace JSONL event: {error}"))?;
        self.buffer.clear();
        Ok(Some(event))
    }
}

pub enum TraceMessage {
    Event(TraceEvent),
    ReaderError(String),
    Finished {
        exit_code: Option<i32>,
        stderr: String,
    },
}

#[cfg(test)]
mod tests {
    use super::{JsonlDecoder, TraceEvent, TraceState, MAX_TRACE_EVENTS};

    fn record(sequence: u64, event_type: &str, text: Option<&str>) -> Vec<u8> {
        let mut value = serde_json::json!({
            "v": 1,
            "type": event_type,
            "seq": sequence
        });
        if let Some(text) = text {
            value["text"] = serde_json::Value::String(text.to_string());
        }
        let mut bytes = serde_json::to_vec(&value).unwrap();
        bytes.push(b'\n');
        bytes
    }

    #[test]
    fn decoder_handles_split_records_and_split_utf8() {
        let line = record(1, "stdout", Some("猫"));
        let split = line.iter().position(|byte| *byte >= 0x80).unwrap() + 1;
        let mut decoder = JsonlDecoder::default();
        assert!(decoder.push(&line[..split]).unwrap().is_empty());
        let events = decoder.push(&line[split..]).unwrap();
        assert_eq!(events.len(), 1);
        assert_eq!(events[0].text.as_deref(), Some("猫"));
        assert!(decoder.finish().unwrap().is_none());
    }

    #[test]
    fn decoder_accepts_a_final_record_without_newline() {
        let mut decoder = JsonlDecoder::default();
        let mut line = record(7, "run.finished", None);
        line.pop();
        assert!(decoder.push(&line).unwrap().is_empty());
        assert_eq!(decoder.finish().unwrap().unwrap().sequence, 7);
    }

    #[test]
    fn state_keeps_latest_statement_and_separate_stdout() {
        let source = br#"{"v":1,"type":"statement","seq":1,"line":4,"bindings":[]}"#;
        let event: TraceEvent = serde_json::from_slice(source).unwrap();
        let stdout: TraceEvent = serde_json::from_slice(&record(2, "stdout", Some("hello\n"))).unwrap();
        let mut state = TraceState::default();
        state.apply(event);
        state.apply(stdout);
        assert!(state.latest_by_line.contains_key(&4));
        assert_eq!(state.stdout, "hello\n");
        assert_eq!(state.events.len(), 2);
    }

    #[test]
    fn decoder_preserves_loop_path_and_binding_changes() {
        let source = br#"{\"v\":1,\"type\":\"statement\",\"seq\":3,\"line\":4,\"loop_id\":2,\"iteration\":3,\"loop_path\":[{\"loop_id\":1,\"iteration\":2},{\"loop_id\":2,\"iteration\":3}],\"changes\":[{\"name\":\"total\",\"kind\":\"changed\",\"before\":{\"name\":\"total\",\"type\":\"number\",\"value\":\"4\",\"fingerprint\":\"old\"},\"after\":{\"name\":\"total\",\"type\":\"number\",\"value\":\"5\",\"fingerprint\":\"new\"}}]}"#;
        let mut decoder = JsonlDecoder::default();
        assert!(decoder.push(source).unwrap().is_empty());
        let event = decoder.finish().unwrap().unwrap();
        assert_eq!(event.loop_id, Some(2));
        assert_eq!(event.iteration, Some(3));
        assert_eq!(event.loop_path.len(), 2);
        assert_eq!(event.loop_path[0].iteration, 2);
        assert_eq!(event.loop_path[1].loop_id, 2);
        assert_eq!(event.changes.len(), 1);
        assert_eq!(event.changes[0].change_kind, "changed");
        assert_eq!(event.changes[0].before.as_ref().unwrap().fingerprint.as_deref(), Some("old"));
        assert_eq!(event.changes[0].after.as_ref().unwrap().value, "5");
    }

    #[test]
    fn state_bounds_retained_event_history() {
        let mut state = TraceState::default();
        for sequence in 1..=MAX_TRACE_EVENTS + 10 {
            state.apply(TraceEvent {
                version: 1,
                event_type: "statement".into(),
                sequence: sequence as u64,
                filename: None,
                line: Some(1),
                column: Some(1),
                kind: None,
                source: None,
                bindings: Vec::new(),
                changes: Vec::new(),
                loop_path: Vec::new(),
                text: None,
                error: None,
                error_kind: None,
                signal: None,
                result: None,
                limit: None,
                success: None,
                loop_id: None,
                iteration: None,
            });
        }
        assert_eq!(state.events.len(), MAX_TRACE_EVENTS);
        assert_eq!(state.events.front().unwrap().sequence, 11);
    }
}
