#include "codegen.hpp"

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
#include <regex>
#include <set>
#include <string>
#include <thread>
#include <utility>
#include <vector>

namespace {
using llvm::StringRef;
namespace json = llvm::json;

constexpr StringRef keywords[] = {
    "let", "let number", "let decimal", "let text", "let bool", "hashmap of", "object",
    "own", "others", "end object", "to", "out", "end function", "self", "if",
    "otherwise", "end if", "while", "end while", "return", "give back",
    "say", "true", "false", "extern cpp function", "extern c function",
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

json::Array diagnostics(StringRef source) {
    try {
        tell::check_program(tell::parse(source.str()));
        return {};
    } catch (const tell::Error& error) {
        return json::Array{diagnostic(error.what(), diagnostic_range(source, error.location))};
    } catch (const std::exception& error) {
        return json::Array{diagnostic(std::string("tellc: ") + error.what())};
    }
}


struct ForeignFunctionInfo {
    std::string name;
    std::string signature;
    std::string documentation;
    std::string snippet;
};
using ForeignFunctions = std::map<std::string, ForeignFunctionInfo>;
using ForeignAliases = std::map<std::string, ForeignFunctions>;

std::string shell_quote(const std::string& value) {
    std::string quoted = "'";
    for (char character : value) {
        if (character == '\'') quoted += "'\\''";
        else quoted += character;
    }
    quoted += "'";
    return quoted;
}

std::string path_from_uri(StringRef uri) {
    if (!uri.startswith("file://")) return {};
    std::string encoded = uri.drop_front(7).str();
    std::string decoded;
    decoded.reserve(encoded.size());
    for (size_t index = 0; index < encoded.size(); ++index) {
        if (encoded[index] == '%' && index + 2 < encoded.size()) {
            auto hex = [](char value) -> int {
                if (value >= '0' && value <= '9') return value - '0';
                if (value >= 'a' && value <= 'f') return value - 'a' + 10;
                if (value >= 'A' && value <= 'F') return value - 'A' + 10;
                return -1;
            };
            int high = hex(encoded[index + 1]);
            int low = hex(encoded[index + 2]);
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
        std::isalpha(static_cast<unsigned char>(decoded[1])) && decoded[2] == ':')
        decoded.erase(decoded.begin());
#endif
    return decoded;
}

ForeignAliases inspect_foreign_imports(StringRef uri, const std::string& source) {
    ForeignAliases result;
    std::string lowercase = source;
    std::transform(lowercase.begin(), lowercase.end(), lowercase.begin(),
                   [](unsigned char value) { return static_cast<char>(std::tolower(value)); });
    if (lowercase.find("use the python library called ") == std::string::npos &&
        lowercase.find("use the javascript library called ") == std::string::npos)
        return result;

    const char* configured = std::getenv("TELL_XRAY_EXECUTABLE");
    std::string executable = configured && *configured ? configured : "tell";
    std::filesystem::path directory;
    std::string document_path = path_from_uri(uri);
    try {
        if (!document_path.empty()) directory = std::filesystem::path(document_path).parent_path();
        if (directory.empty() || !std::filesystem::is_directory(directory))
            directory = std::filesystem::temp_directory_path();
    } catch (...) {
        try { directory = std::filesystem::temp_directory_path(); }
        catch (...) { return result; }
    }

    auto unique = std::chrono::steady_clock::now().time_since_epoch().count();
    unique ^= static_cast<long long>(std::hash<std::string>{}(uri.str() + source));
    std::filesystem::path temporary =
        directory / (".tell-lsp-xray-" + std::to_string(unique) + ".tell");
    {
        std::ofstream file(temporary, std::ios::binary);
        if (!file) {
            try {
                temporary = std::filesystem::temp_directory_path() /
                    (".tell-lsp-xray-" + std::to_string(unique) + ".tell");
                file.open(temporary, std::ios::binary);
            } catch (...) { return result; }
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
    const std::string command = shell_quote(executable) + " xray --json " +
        shell_quote(temporary.string()) + " 2>NUL";
    FILE* pipe = _popen(command.c_str(), "r");
#else
    const std::string command = shell_quote(executable) + " xray --json " +
        shell_quote(temporary.string()) + " 2>/dev/null";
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
    if (output.empty()) return result;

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
        auto alias = imported->getString("alias");
        const auto* exports = imported->getArray("exports");
        if (!alias || !exports) continue;
        auto& functions = result[alias->str()];
        for (const auto& export_value : *exports) {
            const auto* function = export_value.getAsObject();
            if (!function) continue;
            auto name = function->getString("name");
            if (!name) continue;
            std::vector<std::string> parameters;
            std::string snippet = name->str() + "(";
            if (const auto* params = function->getArray("parameters")) {
                size_t position = 0;
                for (const auto& parameter_value : *params) {
                    const auto* parameter = parameter_value.getAsObject();
                    if (!parameter) continue;
                    auto parameter_name = parameter->getString("name");
                    auto type = parameter->getString("type");
                    if (!parameter_name) continue;
                    std::string description = parameter_name->str() + ": " +
                        (type ? type->str() : "any");
                    if (auto has_default = parameter->getBoolean("has_default");
                        has_default && *has_default) {
                        if (auto default_value = parameter->getString("default"))
                            description += " = " + default_value->str();
                    } else if (auto optional = parameter->getBoolean("optional");
                               optional && *optional) {
                        description += " (optional)";
                    }
                    parameters.push_back(description);
                    if (position++) snippet += ", ";
                    snippet += std::string(1, '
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
            xray_working.erase(uri);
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
            xray_condition.wait(lock, [this] { return xray_stopping || !xray_pending.empty(); });
            if (xray_stopping) break;
            auto pending = xray_pending.begin();
            const std::string uri = pending->first;
            const std::string source = pending->second;
            xray_pending.erase(pending);
            xray_working.insert(uri);
            const bool superseded = xray_condition.wait_for(
                lock, std::chrono::milliseconds(250), [this, &uri, &source] {
                    auto latest = xray_latest_source.find(uri);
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
            auto latest = xray_latest_source.find(uri);
            if (latest != xray_latest_source.end() && latest->second == source)
                xray_results[uri] = std::move(inspected);
            xray_working.erase(uri);
            xray_condition.notify_all();
        }
    }

    ForeignAliases foreign_functions(const std::string& uri) {
        std::unique_lock<std::mutex> lock(xray_mutex);
        if (xray_results.find(uri) == xray_results.end() &&
            (xray_pending.find(uri) != xray_pending.end() || xray_working.find(uri) != xray_working.end())) {
            xray_condition.wait_for(lock, std::chrono::milliseconds(1800), [this, &uri] {
                return xray_stopping || xray_results.find(uri) != xray_results.end() ||
                       (xray_pending.find(uri) == xray_pending.end() &&
                        xray_working.find(uri) == xray_working.end());
            });
        }
        auto result = xray_results.find(uri);
        return result == xray_results.end() ? ForeignAliases{} : result->second;
    }

    static void send(json::Object message) {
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
        publish(*uri, diagnostics(buffer), document->getInteger("version"));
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
            auto uri = document ? document->getString("uri") : std::nullopt;
            auto line_number = position ? position->getInteger("line") : std::nullopt;
            auto character = position ? position->getInteger("character") : std::nullopt;
            if (uri && line_number && character) {
                auto source = documents.find(uri->str());
                if (source != documents.end()) {
                    std::string line = source_line(source->second, *line_number);
                    auto alias = completion_alias(line, *character);
                    if (alias) {
                        ForeignAliases aliases = foreign_functions(uri->str());
                        auto imported = aliases.find(*alias);
                        if (imported != aliases.end()) {
                            for (const auto& entry : imported->second)
                                items.push_back(foreign_completion_item(entry.second));
                        }
                    }
                }
            }
            result = std::move(items);
        } else if (*method == "textDocument/hover") {
            const auto* params = message.getObject("params");
            const auto* document = params ? params->getObject("textDocument") : nullptr;
            const auto* position = params ? params->getObject("position") : nullptr;
            auto uri = document ? document->getString("uri") : std::nullopt;
            auto line_number = position ? position->getInteger("line") : std::nullopt;
            auto character = position ? position->getInteger("character") : std::nullopt;
            if (uri && line_number && character) {
                auto source = documents.find(uri->str());
                if (source != documents.end()) {
                    std::string line = source_line(source->second, *line_number);
                    auto symbol = hover_symbol(line, *character);
                    if (symbol) {
                        ForeignAliases aliases = foreign_functions(uri->str());
                        auto imported = aliases.find(symbol->first);
                        if (imported != aliases.end()) {
                            auto function = imported->second.find(symbol->second);
                            if (function != imported->second.end()) {
                                std::string value = "**" + function->second.signature + "**";
                                if (!function->second.documentation.empty())
                                    value += "\n\n" + function->second.documentation;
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
) + "{" + std::to_string(position) + ":" +
                        parameter_name->str() + "}";
                }
            }
            snippet += ")";
            auto return_type = function->getString("return_type");
            auto confidence = function->getString("confidence");
            ForeignFunctionInfo info;
            info.name = name->str();
            info.signature = info.name + "(";
            for (size_t index = 0; index < parameters.size(); ++index) {
                if (index) info.signature += ", ";
                info.signature += parameters[index];
            }
            info.signature += ") -> " + (return_type ? return_type->str() : "any") +
                " [" + (confidence ? confidence->str() : "dynamic") + "]";
            info.snippet = snippet;
            if (auto documentation = function->getString("docstring"))
                info.documentation = documentation->str();
            functions[info.name] = std::move(info);
        }
    }
    return result;
}

std::string source_line(const std::string& source, int64_t requested_line) {
    if (requested_line < 0) return {};
    size_t start = 0;
    for (int64_t line = 0; line < requested_line; ++line) {
        size_t next = source.find('\n', start);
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
    std::string prefix = line.take_front(end).str();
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
    for (std::sregex_iterator it(text.begin(), text.end(), pattern), end; it != end; ++it) {
        const size_t start = static_cast<size_t>(it->position());
        const size_t finish = start + static_cast<size_t>(it->length());
        if (cursor >= start && cursor <= finish)
            return std::make_pair((*it)[1].str(), (*it)[2].str());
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

class Server {
    std::map<std::string, std::string> documents;
    bool shutdown_requested = false;

    static void send(json::Object message) {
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
        publish(*uri, diagnostics(buffer), document->getInteger("version"));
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
            result = std::move(items);
        } else if (id) {
            send(json::Object{{"jsonrpc", "2.0"}, {"id", *id},
                  {"error", json::Object{{"code", -32601}, {"message", "Method not found"}}}});
            return true;
        }
        if (id) send(json::Object{{"jsonrpc", "2.0"}, {"id", *id}, {"result", std::move(result)}});
        return true;
    }

public:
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
