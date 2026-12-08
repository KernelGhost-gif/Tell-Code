use serde_json::Value;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ReportKind { Effects, JitInspect, XRay, Race }

impl ReportKind {
    pub fn command_name(self) -> &'static str {
        match self {
            Self::Effects => "effects",
            Self::JitInspect => "jit-inspect",
            Self::XRay => "xray",
            Self::Race => "race",
        }
    }
    fn label(self) -> &'static str {
        match self {
            Self::Effects => "Effects",
            Self::JitInspect => "JIT Inspect",
            Self::XRay => "X-Ray",
            Self::Race => "Race",
        }
    }
}

#[derive(Debug, Clone)]
pub struct ReportOutput {
    pub document: Value,
    pub exit_code: Option<i32>,
    pub stderr: String,
}

#[derive(Debug, Clone, Default)]
struct ReportSlot {
    status: String,
    output: Option<ReportOutput>,
}

#[derive(Debug, Default)]
pub struct ReportState {
    effects: ReportSlot,
    jit: ReportSlot,
    xray: ReportSlot,
    race: ReportSlot,
    pub race_drawer_open: bool,
}

impl ReportState {
    fn slot_mut(&mut self, kind: ReportKind) -> &mut ReportSlot {
        match kind {
            ReportKind::Effects => &mut self.effects,
            ReportKind::JitInspect => &mut self.jit,
            ReportKind::XRay => &mut self.xray,
            ReportKind::Race => &mut self.race,
        }
    }

    pub fn mark_loading(&mut self, kind: ReportKind) {
        self.slot_mut(kind).status = format!("Running tell {} …", kind.command_name());
    }

    pub fn complete(&mut self, kind: ReportKind, output: ReportOutput) {
        let status = match output.exit_code {
            Some(0) => format!("{} · JSON v1 loaded", kind.label()),
            Some(code) => format!("{} · report returned exit {code}", kind.label()),
            None => format!("{} · process status unavailable", kind.label()),
        };
        let slot = self.slot_mut(kind);
        slot.status = status;
        slot.output = Some(output);
    }

    pub fn fail(&mut self, kind: ReportKind, error: String) {
        let slot = self.slot_mut(kind);
        slot.status = format!("{} unavailable · {error}", kind.label());
        slot.output = None;
    }

    pub fn effects_for_line(&self, line: usize) -> String {
        let Some(document) = self.effects.output.as_ref().map(|output| &output.document) else {
            return String::new();
        };
        let mut pills = Vec::new();
        if let Some(functions) = document.get("functions").and_then(Value::as_array) {
            for function in functions {
                if let Some(effects) = function.get("effects").and_then(Value::as_array) {
                    for effect in effects {
                        if number(effect.get("line")) == Some(line as u64) {
                            pills.push(format_effect(effect));
                        }
                    }
                }
            }
        }
        pills.into_iter().take(3).collect::<Vec<_>>().join("  ·  ")
    }

    pub fn effects_panel_text(&self) -> String {
        let Some(output) = self.effects.output.as_ref() else {
            return fallback_status(&self.effects.status, "No effect report loaded · select Effects to run tell effects --json");
        };
        let mut effects = Vec::new();
        if let Some(top) = output.document.get("top_level") {
            collect_effects(top.get("effects"), &mut effects);
        }
        if let Some(functions) = output.document.get("functions").and_then(Value::as_array) {
            for function in functions {
                let name = first_string(function, &["name", "function"]).unwrap_or("function");
                if let Some(items) = function.get("effects").and_then(Value::as_array) {
                    for item in items.iter().take(6) {
                        effects.push(format!("{name}: {}", format_effect(item)));
                    }
                }
            }
        }
        let summary = if effects.is_empty() { "No effects reported".into() }
            else { effects.into_iter().take(5).collect::<Vec<_>>().join("  ·  ") };
        append_stderr(summary, &output.stderr)
    }

    pub fn jit_panel_text(&self) -> String {
        let Some(output) = self.jit.output.as_ref() else {
            return fallback_status(&self.jit.status, "No JIT profile loaded · select JIT Inspect to run tell jit-inspect --json");
        };
        let mut lines = Vec::new();
        if let Some(functions) = output.document.get("functions").and_then(Value::as_array) {
            for function in functions.iter().take(8) {
                let name = first_string(function, &["function", "name"]).unwrap_or("anonymous");
                let tier = first_string(function, &["tier"]).unwrap_or("unknown");
                let calls = number(function.get("calls_total")).unwrap_or(0);
                let hits = number(function.get("specialized_hits")).unwrap_or(0);
                let misses = number(function.get("guard_misses")).unwrap_or(0);
                let deopts = number(function.get("deopt_count")).unwrap_or(0);
                let osr = number(function.get("osr_entries")).unwrap_or(0);
                let compiled = function.get("native_compiled").and_then(Value::as_bool).unwrap_or(false);
                let eligibility = first_string(function, &["eligibility_reason"]).unwrap_or("interpreter");
                lines.push(format!("{name} [{tier}] calls:{calls} specialized:{hits} guards:{misses} deopts:{deopts} OSR:{osr} {}",
                    if compiled { "native" } else { eligibility }));
            }
        }
        if lines.is_empty() { lines.push("JIT profile has no function entries".into()); }
        append_stderr(lines.join("  ·  "), &output.stderr)
    }

    pub fn xray_panel_text(&self) -> String {
        let Some(output) = self.xray.output.as_ref() else {
            return fallback_status(&self.xray.status, "No foreign signatures loaded · select X-Ray to run tell xray --json");
        };
        let mut signatures = Vec::new();
        if let Some(imports) = output.document.get("imports").and_then(Value::as_array) {
            for imported in imports {
                let alias = first_string(imported, &["alias"]).unwrap_or("module");
                let module = first_string(imported, &["module"]).unwrap_or("unknown");
                let mut added = false;
                if let Some(exports) = imported.get("exports").and_then(Value::as_array) {
                    for export in exports.iter().take(6) {
                        let name = first_string(export, &["name"]).unwrap_or("call");
                        let parameters = export.get("parameters").and_then(Value::as_array)
                            .map(|items| items.iter().map(format_parameter).collect::<Vec<_>>().join(", "))
                            .unwrap_or_default();
                        let returns = first_string(export, &["return_type"]).unwrap_or("unknown");
                        let confidence = first_string(export, &["confidence"]).unwrap_or("dynamic");
                        signatures.push(format!("{alias}.{name}({parameters}) -> {returns} [{confidence}]"));
                        added = true;
                    }
                }
                if !added {
                    signatures.push(format!("{alias} → {module} · {}", first_string(imported, &["runtime_status"]).unwrap_or("status unknown")));
                }
            }
        }
        if signatures.is_empty() { signatures.push("No foreign imports found".into()); }
        append_stderr(signatures.into_iter().take(8).collect::<Vec<_>>().join("  ·  "), &output.stderr)
    }

    pub fn race_panel_text(&self) -> String {
        let Some(output) = self.race.output.as_ref() else {
            return fallback_status(&self.race.status, "No race report loaded · select Race Engines to run tell race --json");
        };
        let document = &output.document;
        let summary = document.get("summary").map(|summary| format!(
            "cases:{} passed:{} divergent:{} incompatible:{} unavailable:{} timeouts:{}",
            number(summary.get("cases")).unwrap_or(0),
            number(summary.get("passed")).unwrap_or(0),
            number(summary.get("divergent")).unwrap_or(0),
            number(summary.get("incompatible")).unwrap_or(0),
            number(summary.get("unavailable")).unwrap_or(0),
            number(summary.get("timeouts")).unwrap_or(0),
        )).unwrap_or_else(|| first_string(document, &["verdict", "mode"]).unwrap_or("Race report").to_string());
        let mut engines = Vec::new();
        if let Some(items) = document.get("engines").and_then(Value::as_array) {
            for engine in items {
                let name = first_string(engine, &["name", "engine"]).unwrap_or("engine");
                let status = first_string(engine, &["status"]).unwrap_or("unknown");
                let mut passed = 0u64;
                let mut divergent = 0u64;
                let mut other = 0u64;
                if let Some(results) = engine.get("results").and_then(Value::as_array) {
                    for result in results {
                        match first_string(result, &["status"]).unwrap_or("UNKNOWN").to_ascii_uppercase().as_str() {
                            "PASS" | "PASSED" => passed += 1,
                            "DIVERGENT" | "FAILED" => divergent += 1,
                            _ => other += 1,
                        }
                    }
                }
                engines.push(format!("{name} [{status}] pass:{passed} divergent:{divergent} other:{other}"));
            }
        }
        if engines.is_empty() { engines.push("No engine rows in report".into()); }
        append_stderr(format!("{summary} · {}", engines.join("  ·  ")), &output.stderr)
    }
}

fn fallback_status(status: &str, fallback: &str) -> String {
    if status.is_empty() { fallback.into() } else { status.into() }
}
fn collect_effects(value: Option<&Value>, output: &mut Vec<String>) {
    if let Some(items) = value.and_then(Value::as_array) {
        output.extend(items.iter().take(8).map(format_effect));
    }
}
fn format_effect(value: &Value) -> String {
    if let Some(text) = value.as_str() { return text.to_string(); }
    let effect = first_string(value, &["effect", "name", "kind"]).unwrap_or("effect");
    let certainty = first_string(value, &["certainty"]).unwrap_or("observed");
    let line = number(value.get("line")).map(|line| format!("L{line}")).unwrap_or_default();
    let detail = first_string(value, &["detail", "via"]).unwrap_or("");
    format!("{effect} [{certainty}] {line} {detail}").trim().to_string()
}
fn format_parameter(value: &Value) -> String {
    let name = first_string(value, &["name"]).unwrap_or("arg");
    let ty = first_string(value, &["type"]).unwrap_or("unknown");
    if let Some(default) = first_string(value, &["default"]) {
        format!("{name}: {ty} = {default}")
    } else if value.get("optional").and_then(Value::as_bool).unwrap_or(false) {
        format!("{name}: {ty}?")
    } else {
        format!("{name}: {ty}")
    }
}
fn first_string<'a>(value: &'a Value, fields: &[&str]) -> Option<&'a str> {
    fields.iter().find_map(|field| value.get(*field).and_then(Value::as_str))
}
fn number(value: Option<&Value>) -> Option<u64> {
    value.and_then(Value::as_u64)
}
fn append_stderr(text: String, stderr: &str) -> String {
    if stderr.is_empty() { text } else { format!("{text} · note: {stderr}") }
}

#[cfg(test)]
mod tests {
    use super::{ReportKind, ReportOutput, ReportState};
    use serde_json::json;

    fn state(kind: ReportKind, document: serde_json::Value) -> ReportState {
        let mut state = ReportState::default();
        state.complete(kind, ReportOutput { document, exit_code: Some(0), stderr: String::new() });
        state
    }

    #[test]
    fn effects_render_inline_failure_footprints_by_line() {
        let state = state(ReportKind::Effects, json!({
            "v":1, "functions":[{"name":"load","effects":[{"effect":"file_read","line":8,"certainty":"certain"}]}]
        }));
        assert!(state.effects_for_line(8).contains("file_read"));
        assert!(state.effects_for_line(7).is_empty());
    }

    #[test]
    fn jit_inspection_renders_tier_counters_and_osr() {
        let state = state(ReportKind::JitInspect, json!({
            "functions":[{"function":"sum","tier":"optimized","calls_total":90,"specialized_hits":80,"guard_misses":2,"osr_entries":3,"native_compiled":true}]
        }));
        assert!(state.jit_panel_text().contains("optimized"));
        assert!(state.jit_panel_text().contains("OSR:3"));
    }

    #[test]
    fn xray_renders_alias_qualified_signatures() {
        let state = state(ReportKind::XRay, json!({
            "imports":[{"alias":"py","module":"math","exports":[{"name":"sqrt","parameters":[{"name":"x","type":"number"}],"return_type":"number","confidence":"declared"}]}]
        }));
        assert!(state.xray_panel_text().contains("py.sqrt(x: number) -> number"));
    }

    #[test]
    fn race_report_builds_a_per_engine_leaderboard() {
        let state = state(ReportKind::Race, json!({
            "summary":{"cases":2,"passed":1,"divergent":1},
            "engines":[{"name":"go-jit","status":"available","results":[{"status":"PASS"},{"status":"DIVERGENT"}]}]
        }));
        let panel = state.race_panel_text();
        assert!(panel.contains("go-jit"));
        assert!(panel.contains("pass:1"));
        assert!(panel.contains("divergent:1"));
    }

    #[test]
    fn command_names_match_the_cli_dispatch_contract() {
        assert_eq!(ReportKind::JitInspect.command_name(), "jit-inspect");
        assert_eq!(ReportKind::Race.command_name(), "race");
    }
}
