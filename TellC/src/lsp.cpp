#include "codegen.hpp"
#include "tell/modules.hpp"

#include <llvm/ADT/StringRef.h>
#include <llvm/Support/ConvertUTF.h>
#include <llvm/Support/JSON.h>
#include <llvm/Support/raw_ostream.h>

#include <algorithm>
#include <chrono>
#include <cctype>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <functional>
#include <iostream>
#include <map>
#include <mutex>
#include <optional>
#include <random>
#include <regex>
#include <set>
#include <string>
#include <system_error>
#include <thread>
#include <utility>
#include <vector>

namespace {
using llvm::StringRef;
namespace json = llvm::json;

std::mutex output_mutex;

constexpr StringRef keywords[] = {
    "let", "let number", "let decimal", "let text", "let bool", "hashmap of", "object",
    "own", "others", "end object", "to", "out", "end function", "self", "if",
    "otherwise", "end if", "while", "end while", "return", "give back",
    "say", "true", "false", "extern cpp function", "extern c function",
    "import", "from", "use the module",
};

struct DiagnosticRange {
    size_t line = 0;
    size_t start = 0;
    size_t end = 0;
};

DiagnosticRange diagnostic_range(StringRef source, tell::Location location) {
    DiagnosticRange range;
    auto parts = source.split('\n');
    while (range.line + 1 < location.line && parts.first.size() < source.size()) {
        source = parts.second;
        ++range.line;
        parts = source.split('\n');
    }

    StringRef line = parts.first.rtrim('\r');
    const size_t target = std::min(location.column - 1, line.size());
    size_t offset = 0;
    while (offset < line.size()) {
        const unsigned bytes = llvm::getNumBytesForUTF8(line[offset]);
        if (offset + bytes > target) {
            range.end = range.start + (bytes == 4 ? 2 : 1);
            return range;
        }
        offset += bytes;
        range.start += bytes == 4 ? 2 : 1;
    }
    range.end = range.start;
    return range;
}

json::Object diagnostic(StringRef message, DiagnosticRange range = {}) {
    json::Object positions{
        {"start", json::Object{{"line", range.line}, {"character", range.start}}},
        {"end", json::Object{{"line", range.line}, {"character", range.end}}},
    };
    return json::Object{{"range", std::move(positions)},
            {"severity", 1}, {"source", "tellc"},
            {"message", json::isUTF8(message) ? message.str() : json::fixUTF8(message)}};
}

std::string path_from_uri(StringRef uri);

json::Array diagnostics(StringRef source, StringRef uri) {
    try {
        auto program = tell::resolve_imports(tell::parse(source.str()), path_from_uri(uri));
        tell::check_program(program);
        return {};
    } catch (const tell::Error& error) {
        if (error.location.file) {
            auto message = *error.location.file + ":" + std::to_string(error.location.line) + ":" +
                std::to_string(error.location.column) + ": " + error.what();
            return json::Array{diagnostic(message)};
        }
        return json::Array{diagnostic(error.what(), diagnostic_range(source, error.location))};
    } catch (const std::exception& error) {
        return json::Array{diagnostic(std::string("tellc: ") + error.what())};
    }
}


struct ForeignParameterInfo {
    std::string name;
    std::string type;
    bool optional = false;
    bool has_default = false;
};

struct ForeignFunctionInfo {
    std::string name;
    std::string signature;
    std::string documentation;
    std::string snippet;
    std::vector<ForeignParameterInfo> parameters;
    size_t required_arguments = 0;
    bool declared = false;
};
using ForeignFunctions = std::map<std::string, ForeignFunctionInfo>;
using ForeignAliases = std::map<std::string, ForeignFunctions>;

std::string shell_quote(const std::string& value) {
#ifdef _WIN32
    std::string quoted = "\"";
    for (char character : value) {
        if (character == '"') quoted += "\"\"";
        else quoted += character;
    }
    quoted += "\"";
#else
    std::string quoted = "'";
    for (char character : value) {
        if (character == '\'') quoted += "'\\''";
        else quoted += character;
    }
    quoted += "'";
#endif
    return quoted;
}

#ifdef _WIN32
bool has_windows_cmd_metacharacter(const std::string& value) {
    for (unsigned char character : value) {
        if (character == '\r' || character == '\n' || character == '"' ||
            character == '%' || character == '&' || character == '|' ||
            character == '<' || character == '>' || character == '^' ||
            character == '!') {
            return true;
        }
    }
    return false;
}
#endif

std::string path_from_uri(StringRef uri) {
    if (!uri.starts_with("file://")) return {};
    std::string encoded = uri.drop_front(7).str();
    std::string decoded;
    decoded.reserve(encoded.size());
    auto hex_value = [](char value) -> int {
        if (value >= '0' && value <= '9') return value - '0';
        if (value >= 'a' && value <= 'f') return value - 'a' + 10;
        if (value >= 'A' && value <= 'F') return value - 'A' + 10;
        return -1;
    };
    for (size_t index = 0; index < encoded.size(); ++index) {
        if (encoded[index] == '%' && index + 2 < encoded.size()) {
            const int high = hex_value(encoded[index + 1]);
            const int low = hex_value(encoded[index + 2]);
            if (high >= 0 && low >= 0) {
                decoded.push_back(static_cast<char>((high << 4) | low));
                index += 2;
                continue;
            }
        }
        decoded.push_back(encoded[index]);
    }
#ifdef _WIN32
    if (decoded.size() > 2 && decoded[0] == '/' &&
        std::isalpha(static_cast<unsigned char>(decoded[1])) && decoded[2] == ':') {
        decoded.erase(decoded.begin());
    }
#endif
    return decoded;
}

ForeignAliases inspect_foreign_imports(StringRef uri, const std::string& source) {
    ForeignAliases result;
    std::string lowercase = source;
    std::transform(lowercase.begin(), lowercase.end(), lowercase.begin(),
                   [](unsigned char value) { return static_cast<char>(std::tolower(value)); });
    if (lowercase.find("use the python library called ") == std::string::npos &&
        lowercase.find("use the javascript library called ") == std::string::npos) {
        return result;
    }

    const char* configured = std::getenv("TELL_XRAY_EXECUTABLE");
    const std::string executable = configured && *configured ? configured : "tell";
    std::filesystem::path directory;
    const std::string document_path = path_from_uri(uri);
    try {
        if (!document_path.empty()) {
            directory = std::filesystem::path(document_path).parent_path();
        }
        if (directory.empty() || !std::filesystem::is_directory(directory)) {
            directory = std::filesystem::temp_directory_path();
        }
    } catch (...) {
        try {
            directory = std::filesystem::temp_directory_path();
        } catch (...) {
            return result;
        }
    }

    std::random_device device;
    const unsigned long long random_part =
        (static_cast<unsigned long long>(device()) << 32) ^
        static_cast<unsigned long long>(device());
    const unsigned long long unique =
        static_cast<unsigned long long>(std::chrono::steady_clock::now().time_since_epoch().count()) ^
        static_cast<unsigned long long>(std::hash<std::string>{}(uri.str() + source)) ^
        random_part;
    std::filesystem::path temporary =
        directory / (".tell-lsp-xray-" + std::to_string(unique) + ".tell");
    {
        std::ofstream file(temporary, std::ios::binary);
        if (!file) {
            try {
                temporary = std::filesystem::temp_directory_path() /
                    (".tell-lsp-xray-" + std::to_string(unique) + ".tell");
                file.open(temporary, std::ios::binary);
            } catch (...) {
                return result;
            }
        }
        if (!file) return result;
        file.write(source.data(), static_cast<std::streamsize>(source.size()));
        if (!file.good()) {
            file.close();
            std::error_code ignored;
            std::filesystem::remove(temporary, ignored);
            return result;
        }
    }

#ifdef _WIN32
    if (has_windows_cmd_metacharacter(executable) || has_windows_cmd_metacharacter(temporary.string())) {
        std::error_code ignored;
        std::filesystem::remove(temporary, ignored);
        return result;
    }
#endif
    const std::string command = shell_quote(executable) + " xray --json " +
        shell_quote(temporary.string()) +
#ifdef _WIN32
        " 2>NUL";
    FILE* pipe = _popen(command.c_str(), "r");
#else
        " 2>/dev/null";
    FILE* pipe = popen(command.c_str(), "r");
#endif
    std::string output;
    if (pipe) {
        char buffer[4096];
        while (fgets(buffer, sizeof(buffer), pipe)) {
            output += buffer;
            if (output.size() > 8 * 1024 * 1024) break;
        }
#ifdef _WIN32
        _pclose(pipe);
#else
        pclose(pipe);
#endif
    }
    std::error_code ignored;
    std::filesystem::remove(temporary, ignored);
    if (output.empty() || output.size() > 8 * 1024 * 1024) return result;

    auto parsed = json::parse(output);
    if (!parsed) {
        llvm::consumeError(parsed.takeError());
        return result;
    }
    const auto* root = parsed->getAsObject();
    if (!root || root->getInteger("v").value_or(0) != 1) return result;
    const auto* imports = root->getArray("imports");
    if (!imports) return result;

    for (const auto& value : *imports) {
        const auto* imported = value.getAsObject();
        if (!imported) continue;
        const auto alias = imported->getString("alias");
        const auto* exports = imported->getArray("exports");
        if (!alias || !exports) continue;
        auto& functions = result[alias->str()];
        for (const auto& export_value : *exports) {
            const auto* function = export_value.getAsObject();
            if (!function) continue;
            const auto name = function->getString("name");
            if (!name) continue;

            std::vector<std::string> parameters;
            std::vector<ForeignParameterInfo> parameter_details;
            std::string snippet = name->str() + "(";
            if (const auto* params = function->getArray("parameters")) {
                size_t position = 0;
                for (const auto& parameter_value : *params) {
                    const auto* parameter = parameter_value.getAsObject();
                    if (!parameter) continue;
                    const auto parameter_name = parameter->getString("name");
                    const auto type = parameter->getString("type");
                    if (!parameter_name) continue;

                    ForeignParameterInfo details;
                    details.name = parameter_name->str();
                    details.type = type ? type->str() : "any";
                    details.has_default = parameter->getBoolean("has_default").value_or(false);
                    details.optional = parameter->getBoolean("optional").value_or(false);
                    if (!details.has_default && !details.optional) {
                        // Required arity is derived from the same metadata used by hover/completion.
                    }
                    parameter_details.push_back(std::move(details));

                    std::string description = parameter_name->str() + ": " +
                        (type ? type->str() : "any");
                    if (auto has_default = parameter->getBoolean("has_default");
                        has_default && *has_default) {
                        if (auto default_value = parameter->getString("default")) {
                            description += " = " + default_value->str();
                        }
                    } else if (auto optional = parameter->getBoolean("optional");
                               optional && *optional) {
                        description += " (optional)";
                    }
                    parameters.push_back(description);

                    if (position++ != 0) snippet += ", ";
                    snippet.push_back(static_cast<char>(36));
                    snippet += "{" + std::to_string(position) + ":" +
                        parameter_name->str() + "}";
                }
            }
            snippet += ")";

            const auto return_type = function->getString("return_type");
            const auto confidence = function->getString("confidence");
            ForeignFunctionInfo info;
            info.name = name->str();
            info.parameters = std::move(parameter_details);
            info.required_arguments = static_cast<size_t>(std::count_if(
                info.parameters.begin(), info.parameters.end(), [](const ForeignParameterInfo& parameter) {
                    return !parameter.has_default && !parameter.optional;
                }));
            info.declared = confidence && confidence->str() == "declared";
            info.signature = info.name + "(";
            for (size_t index = 0; index < parameters.size(); ++index) {
                if (index != 0) info.signature += ", ";
                info.signature += parameters[index];
            }
            info.signature += ") -> " + (return_type ? return_type->str() : "any") +
                " [" + (confidence ? confidence->str() : "dynamic") + "]";
            info.snippet = std::move(snippet);
            if (auto documentation = function->getString("docstring")) {
                info.documentation = documentation->str();
            }
            functions[info.name] = std::move(info);
        }
    }
    return result;
}

std::string source_line(const std::string& source, int64_t requested_line) {
    if (requested_line < 0) return {};
    size_t start = 0;
    for (int64_t line = 0; line < requested_line; ++line) {
        const size_t next = source.find('\n', start);
        if (next == std::string::npos) return {};
        start = next + 1;
    }
    size_t end = source.find('\n', start);
    if (end == std::string::npos) end = source.size();
    if (end > start && source[end - 1] == '\r') --end;
    return source.substr(start, end - start);
}

std::optional<std::string> completion_alias(StringRef line, int64_t character) {
    const size_t end = std::min<size_t>(
        character < 0 ? 0 : static_cast<size_t>(character), line.size());
    const std::string prefix = line.take_front(end).str();
    static const std::regex pattern(R"(([A-Za-z_][A-Za-z0-9_]*)\.$)");
    std::smatch match;
    if (!std::regex_search(prefix, match, pattern)) return std::nullopt;
    return match[1].str();
}

std::optional<std::pair<std::string, std::string>>
hover_symbol(StringRef line, int64_t character) {
    static const std::regex pattern(R"(([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z_$][A-Za-z0-9_$]*))");
    const std::string text = line.str();
    const size_t cursor = std::min<size_t>(
        character < 0 ? 0 : static_cast<size_t>(character), text.size());
    for (std::sregex_iterator iterator(text.begin(), text.end(), pattern), end;
         iterator != end; ++iterator) {
        const size_t start = static_cast<size_t>(iterator->position());
        const size_t finish = start + static_cast<size_t>(iterator->length());
        if (cursor >= start && cursor <= finish) {
            return std::make_pair((*iterator)[1].str(), (*iterator)[2].str());
        }
    }
    return std::nullopt;
}

json::Object foreign_completion_item(const ForeignFunctionInfo& function) {
    std::string documentation = function.documentation;
    if (documentation.empty()) documentation = function.signature;
    return json::Object{
        {"label", function.name},
        {"kind", 3},
        {"detail", function.signature},
        {"documentation", json::Object{{"kind", "markdown"}, {"value", documentation}}},
        {"insertText", function.snippet},
        {"insertTextFormat", 2},
    };
}


struct ForeignCallSite {
    std::string alias;
    std::string function;
    size_t start = 0;
    size_t open = 0;
    size_t finish = 0;
    size_t argument_count = 0;
    bool closed = false;
    std::vector<size_t> commas;
};

std::string mask_non_code(StringRef source) {
    std::string masked = source.str();
    enum class State { Code, Single, Double, Backtick, LineComment, BlockComment };
    State state = State::Code;
    for (size_t i = 0; i < masked.size(); ++i) {
        const char value = masked[i];
        const char next = i + 1 < masked.size() ? masked[i + 1] : '\0';
        auto blank = [&masked](size_t index) {
            if (masked[index] != '\n' && masked[index] != '\r') masked[index] = ' ';
        };
        switch (state) {
        case State::Code:
            if (value == '\'') state = State::Single;
            else if (value == '"') state = State::Double;
            else if (value == '`') state = State::Backtick;
            else if (value == '#' ) {
                state = State::LineComment;
                blank(i);
            } else if (value == '/' && next == '/') {
                state = State::LineComment;
                blank(i);
                blank(++i);
            } else if (value == '/' && next == '*') {
                state = State::BlockComment;
                blank(i);
                blank(++i);
            }
            break;
        case State::Single:
        case State::Double:
        case State::Backtick: {
            const char delimiter = state == State::Single ? '\'' :
                (state == State::Double ? '"' : '`');
            if (value == '\\') {
                blank(i);
                if (i + 1 < masked.size()) blank(++i);
            } else if (value == delimiter) {
                state = State::Code;
            } else {
                blank(i);
            }
            break;
        }
        case State::LineComment:
            if (value == '\n') state = State::Code;
            else blank(i);
            break;
        case State::BlockComment:
            if (value == '*' && next == '/') {
                blank(i);
                blank(++i);
                state = State::Code;
            } else {
                blank(i);
            }
            break;
        }
    }
    return masked;
}

bool has_non_space(StringRef value) {
    for (unsigned char character : value) {
        if (!std::isspace(character)) return true;
    }
    return false;
}

std::vector<ForeignCallSite> foreign_call_sites(StringRef source) {
    const std::string masked = mask_non_code(source);
    static const std::regex call_pattern(
        R"(([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z_$][A-Za-z0-9_$]*)[[:space:]]*\()");
    std::vector<ForeignCallSite> calls;
    for (std::sregex_iterator it(masked.begin(), masked.end(), call_pattern), end; it != end; ++it) {
        ForeignCallSite call;
        call.alias = (*it)[1].str();
        call.function = (*it)[2].str();
        call.start = static_cast<size_t>(it->position());
        call.open = call.start + static_cast<size_t>(it->length()) - 1;
        size_t segment_start = call.open + 1;
        int parentheses = 0;
        int brackets = 0;
        int braces = 0;
        for (size_t index = segment_start; index < masked.size(); ++index) {
            const char value = masked[index];
            if (value == '(') {
                ++parentheses;
            } else if (value == ')') {
                if (parentheses == 0 && brackets == 0 && braces == 0) {
                    if (has_non_space(StringRef(masked).slice(segment_start, index))) {
                        ++call.argument_count;
                    }
                    call.closed = true;
                    call.finish = index + 1;
                    break;
                }
                if (parentheses > 0) --parentheses;
            } else if (value == '[') {
                ++brackets;
            } else if (value == ']' && brackets > 0) {
                --brackets;
            } else if (value == '{') {
                ++braces;
            } else if (value == '}' && braces > 0) {
                --braces;
            } else if (value == ',' && parentheses == 0 && brackets == 0 && braces == 0) {
                if (has_non_space(StringRef(masked).slice(segment_start, index))) {
                    ++call.argument_count;
                }
                call.commas.push_back(index);
                segment_start = index + 1;
            }
        }
        if (!call.closed) {
            if (has_non_space(StringRef(masked).drop_front(segment_start))) {
                ++call.argument_count;
            }
            call.finish = masked.size();
        }
        calls.push_back(std::move(call));
    }
    return calls;
}

std::pair<int64_t, int64_t> position_for_offset(StringRef source, size_t offset) {
    int64_t line = 0;
    int64_t character = 0;
    const size_t limit = std::min(offset, source.size());
    for (size_t index = 0; index < limit;) {
        const unsigned char value = static_cast<unsigned char>(source[index]);
        if (value == '\n') {
            ++line;
            character = 0;
            ++index;
            continue;
        }
        const unsigned bytes = llvm::getNumBytesForUTF8(value);
        const size_t width = bytes == 0 ? 1 : bytes;
        character += width == 4 ? 2 : 1;
        index += width;
    }
    return {line, character};
}

size_t byte_offset_at_position(StringRef source, int64_t requested_line, int64_t requested_character) {
    if (requested_line < 0 || requested_character < 0) return 0;
    size_t start = 0;
    for (int64_t line = 0; line < requested_line; ++line) {
        const size_t next = source.find('\n', start);
        if (next == StringRef::npos) return source.size();
        start = next + 1;
    }
    const size_t newline = source.find('\n', start);
    const size_t end = newline == StringRef::npos ? source.size() : newline;
    int64_t character = 0;
    size_t index = start;
    while (index < end && character < requested_character) {
        const unsigned char value = static_cast<unsigned char>(source[index]);
        const unsigned bytes = llvm::getNumBytesForUTF8(value);
        const size_t width = bytes == 0 ? 1 : bytes;
        const int64_t units = width == 4 ? 2 : 1;
        if (character + units > requested_character) break;
        character += units;
        index += width;
    }
    return index;
}

json::Object offset_range(StringRef source, size_t start, size_t end) {
    const auto first = position_for_offset(source, start);
    const auto last = position_for_offset(source, end);
    return json::Object{
        {"start", json::Object{{"line", first.first}, {"character", first.second}}},
        {"end", json::Object{{"line", last.first}, {"character", last.second}}},
    };
}

json::Array foreign_arity_diagnostics(StringRef source, const ForeignAliases& aliases) {
    json::Array result;
    for (const auto& call : foreign_call_sites(source)) {
        if (!call.closed) continue;
        const auto imported = aliases.find(call.alias);
        if (imported == aliases.end()) continue;
        const auto function = imported->second.find(call.function);
        if (function == imported->second.end() || !function->second.declared) continue;
        const auto& info = function->second;
        const size_t maximum = info.parameters.size();
        const size_t actual = call.argument_count;
        if (actual >= info.required_arguments && actual <= maximum) continue;

        std::string expected;
        if (info.required_arguments == maximum) {
            expected = std::to_string(maximum);
        } else {
            expected = std::to_string(info.required_arguments) + " to " + std::to_string(maximum);
        }
        std::string message = call.alias + "." + call.function + " expects " + expected +
            " argument(s), got " + std::to_string(actual);
        result.push_back(json::Object{
            {"range", offset_range(source, call.start, call.open)},
            {"severity", 2},
            {"source", "tell-xray"},
            {"message", message},
        });
    }
    return result;
}

std::optional<std::pair<ForeignCallSite, size_t>> active_foreign_call(
    StringRef source, size_t cursor, const ForeignAliases& aliases) {
    std::optional<std::pair<ForeignCallSite, size_t>> active;
    for (auto call : foreign_call_sites(source)) {
        if (cursor <= call.open || cursor > call.finish) continue;
        const auto imported = aliases.find(call.alias);
        if (imported == aliases.end() || imported->second.find(call.function) == imported->second.end()) {
            continue;
        }
        size_t parameter = 0;
        for (size_t comma : call.commas) {
            if (comma < cursor) ++parameter;
        }
        if (!active || call.open > active->first.open) {
            active = std::make_pair(std::move(call), parameter);
        }
    }
    return active;
}

class Server {
    std::map<std::string, std::string> documents;
    bool shutdown_requested = false;
    std::mutex xray_mutex;
    std::condition_variable xray_condition;
    bool xray_stopping = false;
    std::map<std::string, std::string> xray_latest_source;
    std::map<std::string, std::string> xray_pending;
    std::set<std::string> xray_working;
    std::map<std::string, ForeignAliases> xray_results;
    std::thread xray_thread;

    void schedule_xray(const std::string& uri, const std::string& source) {
        std::string normalized = source;
        std::transform(normalized.begin(), normalized.end(), normalized.begin(),
                       [](unsigned char value) { return static_cast<char>(std::tolower(value)); });
        std::lock_guard<std::mutex> guard(xray_mutex);
        xray_latest_source[uri] = source;
        if (normalized.find("use the python library called ") == std::string::npos &&
            normalized.find("use the javascript library called ") == std::string::npos) {
            xray_pending.erase(uri);
            xray_results[uri] = {};
        } else {
            xray_results.erase(uri);
            xray_pending[uri] = source;
        }
        xray_condition.notify_all();
    }

    void clear_xray(const std::string& uri) {
        std::lock_guard<std::mutex> guard(xray_mutex);
        xray_latest_source.erase(uri);
        xray_pending.erase(uri);
        xray_working.erase(uri);
        xray_results.erase(uri);
        xray_condition.notify_all();
    }

    void xray_loop() {
        std::unique_lock<std::mutex> lock(xray_mutex);
        while (!xray_stopping) {
            xray_condition.wait(lock, [this] {
                return xray_stopping || !xray_pending.empty();
            });
            if (xray_stopping) break;
            auto pending = xray_pending.begin();
            const std::string uri = pending->first;
            const std::string source = pending->second;
            xray_pending.erase(pending);
            xray_working.insert(uri);
            const bool superseded = xray_condition.wait_for(
                lock, std::chrono::milliseconds(250), [this, &uri, &source] {
                    const auto latest = xray_latest_source.find(uri);
                    return xray_stopping || latest == xray_latest_source.end() ||
                           latest->second != source;
                });
            if (xray_stopping) break;
            if (superseded) {
                xray_working.erase(uri);
                xray_condition.notify_all();
                continue;
            }
            lock.unlock();
            ForeignAliases inspected = inspect_foreign_imports(uri, source);
            lock.lock();
            const auto latest = xray_latest_source.find(uri);
            const bool is_latest = latest != xray_latest_source.end() && latest->second == source;
            if (is_latest) {
                xray_results[uri] = inspected;
            }
            xray_working.erase(uri);
            xray_condition.notify_all();

            if (is_latest) {
                lock.unlock();
                json::Array published = diagnostics(source, uri);
                json::Array warnings = foreign_arity_diagnostics(source, inspected);
                for (auto& warning : warnings) published.push_back(std::move(warning));
                lock.lock();
                const auto current = xray_latest_source.find(uri);
                if (current != xray_latest_source.end() && current->second == source) {
                    lock.unlock();
                    publish(uri, std::move(published));
                    lock.lock();
                }
            }
        }
    }

    ForeignAliases foreign_functions(const std::string& uri) {
        std::unique_lock<std::mutex> lock(xray_mutex);
        if (xray_results.find(uri) == xray_results.end() &&
            (xray_pending.find(uri) != xray_pending.end() ||
             xray_working.find(uri) != xray_working.end())) {
            xray_condition.wait_for(lock, std::chrono::milliseconds(1800), [this, &uri] {
                return xray_stopping || xray_results.find(uri) != xray_results.end() ||
                       (xray_pending.find(uri) == xray_pending.end() &&
                        xray_working.find(uri) == xray_working.end());
            });
        }
        const auto found = xray_results.find(uri);
        return found == xray_results.end() ? ForeignAliases{} : found->second;
    }

    static void send(json::Object message) {
        std::lock_guard<std::mutex> guard(output_mutex);
        std::string body;
        llvm::raw_string_ostream(body) << json::Value(std::move(message));
        std::cout << "Content-Length: " << body.size() << "\r\n\r\n" << body << std::flush;
    }

    static void publish(StringRef uri, json::Array items,
                        std::optional<int64_t> version = std::nullopt) {
        json::Object params{{"uri", uri}, {"diagnostics", std::move(items)}};
        if (version) params["version"] = *version;
        send(json::Object{{"jsonrpc", "2.0"}, {"method", "textDocument/publishDiagnostics"},
              {"params", std::move(params)}});
    }

    void update_document(StringRef method, const json::Object* params) {
        const auto* document = params ? params->getObject("textDocument") : nullptr;
        if (!document) return;
        auto uri = document->getString("uri");
        if (!uri) return;

        if (method == "textDocument/didClose") {
            documents.erase(uri->str());
            clear_xray(uri->str());
            publish(*uri, {});
            return;
        }

        std::optional<StringRef> source;
        if (method == "textDocument/didOpen") {
            source = document->getString("text");
        } else {
            if (documents.find(uri->str()) == documents.end()) return;
            const auto* changes = params->getArray("contentChanges");
            if (!changes || changes->empty()) return;
            const auto* change = changes->back().getAsObject();
            if (change && !change->get("range")) source = change->getString("text");
        }
        if (!source) return;

        auto& buffer = documents[uri->str()];
        buffer = source->str();
        schedule_xray(uri->str(), buffer);
        publish(*uri, diagnostics(buffer, *uri), document->getInteger("version"));
    }

    bool handle(const json::Object& message) {
        auto method = message.getString("method");
        if (!method) return true;
        if (*method == "exit") return false;

        const auto* id = message.get("id");
        json::Value result = nullptr;
        if (*method == "initialize") {
            result = json::Object{
                {"capabilities", json::Object{
                                     {"textDocumentSync", json::Object{{"openClose", true}, {"change", 1}}},
                                     {"completionProvider", json::Object{}},
                                     {"hoverProvider", true},
                                     {"signatureHelpProvider", json::Object{
                                         {"triggerCharacters", json::Array{"(", ","}}}},
                                 }},
                {"serverInfo", json::Object{{"name", "tell-lsp"}, {"version", "0.1.0"}}},
            };
        } else if (*method == "shutdown") {
            shutdown_requested = true;
        } else if (*method == "textDocument/didOpen" || *method == "textDocument/didChange" ||
                   *method == "textDocument/didClose") {
            update_document(*method, message.getObject("params"));
        } else if (*method == "textDocument/completion") {
            json::Array items;
            for (StringRef word : keywords) items.push_back(json::Object{{"label", word}, {"kind", 14}});
            const auto* params = message.getObject("params");
            const auto* document = params ? params->getObject("textDocument") : nullptr;
            const auto* position = params ? params->getObject("position") : nullptr;
            const auto uri = document ? document->getString("uri") : std::nullopt;
            const auto line_number = position ? position->getInteger("line") : std::nullopt;
            const auto character = position ? position->getInteger("character") : std::nullopt;
            if (uri && line_number && character) {
                const auto source = documents.find(uri->str());
                if (source != documents.end()) {
                    const std::string line = source_line(source->second, *line_number);
                    const auto alias = completion_alias(line, *character);
                    if (alias) {
                        const ForeignAliases aliases = foreign_functions(uri->str());
                        const auto imported = aliases.find(*alias);
                        if (imported != aliases.end()) {
                            for (const auto& entry : imported->second) {
                                items.push_back(foreign_completion_item(entry.second));
                            }
                        }
                    }
                }
            }
            result = std::move(items);
        } else if (*method == "textDocument/signatureHelp") {
            const auto* params = message.getObject("params");
            const auto* document = params ? params->getObject("textDocument") : nullptr;
            const auto* position = params ? params->getObject("position") : nullptr;
            const auto uri = document ? document->getString("uri") : std::nullopt;
            const auto line_number = position ? position->getInteger("line") : std::nullopt;
            const auto character = position ? position->getInteger("character") : std::nullopt;
            if (uri && line_number && character) {
                const auto source = documents.find(uri->str());
                if (source != documents.end()) {
                    const ForeignAliases aliases = foreign_functions(uri->str());
                    const size_t cursor = byte_offset_at_position(source->second, *line_number, *character);
                    const auto call = active_foreign_call(source->second, cursor, aliases);
                    if (call) {
                        const auto imported = aliases.find(call->first.alias);
                        const auto function = imported->second.find(call->first.function);
                        const auto& info = function->second;
                        json::Array parameters;
                        for (const auto& parameter : info.parameters) {
                            std::string label = parameter.name + ": " + parameter.type;
                            if (parameter.has_default) label += " (optional)";
                            else if (parameter.optional) label += " (optional)";
                            parameters.push_back(json::Object{{"label", label}});
                        }
                        json::Object signature{{"label", info.signature}, {"parameters", std::move(parameters)}};
                        if (!info.documentation.empty()) {
                            signature["documentation"] = json::Object{
                                {"kind", "markdown"}, {"value", info.documentation}};
                        }
                        json::Array signatures;
                        signatures.push_back(std::move(signature));
                        json::Object help{{"signatures", std::move(signatures)}, {"activeSignature", 0}};
                        if (!info.parameters.empty()) {
                            help["activeParameter"] = static_cast<int64_t>(
                                std::min(call->second, info.parameters.size() - 1));
                        }
                        result = std::move(help);
                    }
                }
            }
        } else if (*method == "textDocument/hover") {
            const auto* params = message.getObject("params");
            const auto* document = params ? params->getObject("textDocument") : nullptr;
            const auto* position = params ? params->getObject("position") : nullptr;
            const auto uri = document ? document->getString("uri") : std::nullopt;
            const auto line_number = position ? position->getInteger("line") : std::nullopt;
            const auto character = position ? position->getInteger("character") : std::nullopt;
            if (uri && line_number && character) {
                const auto source = documents.find(uri->str());
                if (source != documents.end()) {
                    const std::string line = source_line(source->second, *line_number);
                    const auto symbol = hover_symbol(line, *character);
                    if (symbol) {
                        const ForeignAliases aliases = foreign_functions(uri->str());
                        const auto imported = aliases.find(symbol->first);
                        if (imported != aliases.end()) {
                            const auto function = imported->second.find(symbol->second);
                            if (function != imported->second.end()) {
                                std::string value = "**" + function->second.signature + "**";
                                if (!function->second.documentation.empty()) {
                                    value += "\n\n" + function->second.documentation;
                                }
                                result = json::Object{{"contents", json::Object{
                                    {"kind", "markdown"}, {"value", value}}}};
                            }
                        }
                    }
                }
            }
        } else if (id) {
            send(json::Object{{"jsonrpc", "2.0"}, {"id", *id},
                  {"error", json::Object{{"code", -32601}, {"message", "Method not found"}}}});
            return true;
        }
        if (id) send(json::Object{{"jsonrpc", "2.0"}, {"id", *id}, {"result", std::move(result)}});
        return true;
    }

public:
    Server() : xray_thread([this] { xray_loop(); }) {}
    ~Server() {
        {
            std::lock_guard<std::mutex> guard(xray_mutex);
            xray_stopping = true;
        }
        xray_condition.notify_all();
        if (xray_thread.joinable()) xray_thread.join();
    }

    int run() {
        // Allow large editor buffers while bounding the allocation from a frame header.
        constexpr size_t max_message_size = 32 * 1024 * 1024;
        for (;;) {
            std::optional<size_t> length;
            for (std::string header;;) {
                if (!std::getline(std::cin, header))
                    return shutdown_requested && header.empty() && !length ? 0 : 1;
                auto line = StringRef(header).rtrim('\r');
                if (line.empty()) break;
                auto separator = line.find(':');
                if (separator == StringRef::npos) return 1;
                auto fields = line.split(':');
                if (fields.first.trim().equals_insensitive("Content-Length")) {
                    size_t size;
                    if (length || fields.second.trim().getAsInteger(10, size) || size > max_message_size)
                        return 1;
                    length = size;
                }
            }
            if (!length) return 1;
            std::string body(*length, '\0');
            if (!std::cin.read(body.data(), body.size())) return 1;
            auto value = json::parse(body);
            if (!value) {
                llvm::consumeError(value.takeError());
                return 1;
            }
            const auto* message = value->getAsObject();
            if (!message) return 1;
            if (!handle(*message)) return shutdown_requested ? 0 : 1;
        }
    }
};
} // namespace

int main() {
    std::cin.tie(nullptr);
    return Server{}.run();
}
