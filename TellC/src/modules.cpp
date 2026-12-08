#include "tell/modules.hpp"

#include <cctype>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <map>
#include <memory>
#include <set>
#include <system_error>
#include <utility>

namespace tell {
namespace {
namespace fs = std::filesystem;

enum class SymbolKind { Callable, Object, Variable };

struct Symbol {
    SymbolKind kind;
    std::string internal_name;
};

struct ModuleRecord {
    std::string prefix;
    bool loading = true;
    bool emitted = false;
    std::map<std::string, Symbol> symbols;
    Program program;
    std::map<size_t, ModuleRecord*> dependencies;
};

struct Context {
    ModuleRecord* owner;
    std::map<std::string, ModuleRecord*> module_aliases;
    std::map<std::string, Symbol> imported_symbols;
    std::map<std::string, std::string> standard_module_aliases;
    std::map<std::string, std::string> standard_name_aliases;

    const Symbol* find_symbol(const std::string& name) const {
        auto imported = imported_symbols.find(name);
        if (imported != imported_symbols.end()) return &imported->second;
        if (!owner) return nullptr;
        auto own = owner->symbols.find(name);
        return own == owner->symbols.end() ? nullptr : &own->second;
    }
};

[[noreturn]] void fail(Location location, const std::string& message) {
    throw Error(location, message);
}

class Loader {
    std::map<std::string, std::unique_ptr<ModuleRecord>> modules;
    std::string root_path;

    static bool is_standard_math(const Stmt& statement) {
        return !statement.import_local_file && statement.import_module == "math";
    }

    static std::string default_alias(const Stmt& statement) {
        if (!statement.import_alias.empty()) return statement.import_alias;
        if (statement.import_local_file) return fs::path(statement.import_module).stem().string();
        const auto separator = statement.import_module.rfind('.');
        return separator == std::string::npos ? statement.import_module : statement.import_module.substr(separator + 1);
    }

    static std::string requested_path(const Stmt& statement, const std::string& importing_file) {
        fs::path requested;
        if (statement.import_local_file) {
            requested = fs::path(statement.import_module);
        } else {
            std::string relative = statement.import_module;
            for (char& character : relative) if (character == '.') character = fs::path::preferred_separator;
            requested = fs::path(relative);
        }
        if (requested.empty() || statement.import_module.find(char(0)) != std::string::npos)
            fail(statement.location, "invalid Tell module path");
        if (requested.is_absolute()) fail(statement.location, "Tell module paths must be relative");
        if (requested.extension().empty()) requested += ".tell";
        if (requested.extension() != ".tell")
            fail(statement.location, "Tell modules must use the .tell extension");
        std::error_code error;
        auto resolved = fs::canonical(fs::path(importing_file).parent_path() / requested, error);
        if (error) fail(statement.location, "cannot load Tell module '" + statement.import_module + "': " + error.message());
        if (!fs::is_regular_file(resolved, error))
            fail(statement.location, "Tell module '" + statement.import_module + "' must be a regular file");
        return resolved.string();
    }

    static void collect_symbols(ModuleRecord& record) {
        for (const auto& statement : record.program.statements) {
            SymbolKind kind;
            switch (statement.kind) {
            case Stmt::Kind::Function:
            case Stmt::Kind::ForeignFunction:
                kind = SymbolKind::Callable;
                break;
            case Stmt::Kind::Object:
                kind = SymbolKind::Object;
                break;
            case Stmt::Kind::Let:
                kind = SymbolKind::Variable;
                break;
            case Stmt::Kind::Unpack:
                fail(statement.location, "module-level unpack declarations are not supported by TellC");
            default:
                continue;
            }
            if (statement.name == "self")
                fail(statement.location, "invalid module declaration 'self'");
            if (!record.symbols.emplace(statement.name, Symbol{kind, record.prefix + statement.name}).second)
                fail(statement.location, "duplicate module declaration '" + statement.name + "'");
        }
    }

    ModuleRecord& prepare_module(const std::string& path, Location import_location) {
        if (path == root_path)
            fail(import_location, "circular Tell module import detected for '" + path + "'");
        auto found = modules.find(path);
        if (found != modules.end()) {
            if (found->second->loading)
                fail(import_location, "circular Tell module import detected for '" + path + "'");
            return *found->second;
        }

        auto record = std::make_unique<ModuleRecord>();
        // The separator cannot appear in a source identifier.
        record->prefix = "$module." + std::to_string(modules.size()) + ".";
        auto* result = record.get();
        modules.emplace(path, std::move(record));

        std::ifstream input(path, std::ios::binary);
        if (!input) fail(import_location, "cannot read Tell module '" + path + "'");
        std::string source((std::istreambuf_iterator<char>(input)), {});
        result->program = parse(source, path);
        collect_symbols(*result);
        prepare(result->program, result, path, result->dependencies);
        result->loading = false;
        return *result;
    }

    void prepare(Program& program, ModuleRecord* owner, const std::string& source_path,
                 std::map<size_t, ModuleRecord*>& dependencies) {
        Context context{owner};
        std::set<std::string> declared_names;
        for (const auto& statement : program.statements) {
            if (statement.kind == Stmt::Kind::Function || statement.kind == Stmt::Kind::ForeignFunction ||
                statement.kind == Stmt::Kind::Object || statement.kind == Stmt::Kind::Let)
                declared_names.insert(statement.name);
            else if (statement.kind == Stmt::Kind::Unpack)
                declared_names.insert(statement.names.begin(), statement.names.end());
        }

        for (size_t i = 0; i < program.statements.size(); ++i) {
            auto& statement = program.statements[i];
            if (statement.kind != Stmt::Kind::Import) continue;
            if (is_standard_math(statement)) {
                if (statement.imported_names.empty()) {
                    auto alias = default_alias(statement);
                    if (alias == "self" || declared_names.count(alias))
                        fail(statement.location, "import alias '" + alias + "' conflicts with a module declaration");
                    if (context.module_aliases.count(alias) || context.imported_symbols.count(alias) ||
                        context.standard_name_aliases.count(alias))
                        fail(statement.location, "duplicate import alias '" + alias + "'");
                    auto renamed = owner ? owner->prefix + "import." + alias : alias;
                    context.standard_module_aliases[alias] = renamed;
                    if (owner) statement.import_alias = renamed;
                } else {
                    for (auto& imported : statement.imported_names) {
                        if (imported.alias == "self" || declared_names.count(imported.alias))
                            fail(imported.location, "imported name '" + imported.alias + "' conflicts with a module declaration");
                        if (context.module_aliases.count(imported.alias) || context.imported_symbols.count(imported.alias) ||
                            context.standard_module_aliases.count(imported.alias))
                            fail(imported.location, "duplicate imported name '" + imported.alias + "'");
                        auto renamed = owner ? owner->prefix + "import." + imported.alias : imported.alias;
                        context.standard_name_aliases[imported.alias] = renamed;
                        if (owner) imported.alias = renamed;
                    }
                }
                continue;
            }

            auto path = requested_path(statement, source_path);
            auto& dependency = prepare_module(path, statement.location);
            dependencies.emplace(i, &dependency);
            if (statement.imported_names.empty()) {
                const auto alias = default_alias(statement);
                if (alias == "self" || alias.empty() || declared_names.count(alias))
                    fail(statement.location, "import alias '" + alias + "' conflicts with a module declaration");
                auto existing = context.module_aliases.find(alias);
                if (existing != context.module_aliases.end() && existing->second != &dependency)
                    fail(statement.location, "duplicate import alias '" + alias + "'");
                if (context.imported_symbols.count(alias) || context.standard_module_aliases.count(alias) ||
                    context.standard_name_aliases.count(alias))
                    fail(statement.location, "duplicate import alias '" + alias + "'");
                context.module_aliases[alias] = &dependency;
            } else {
                for (const auto& imported : statement.imported_names) {
                    const auto& symbol = find_module_member(dependency, imported.name, imported.location);
                    if (imported.alias == "self" || declared_names.count(imported.alias))
                        fail(imported.location, "imported name '" + imported.alias + "' conflicts with a module declaration");
                    auto existing = context.imported_symbols.find(imported.alias);
                    if (existing != context.imported_symbols.end() &&
                        existing->second.internal_name != symbol.internal_name)
                        fail(imported.location, "duplicate imported name '" + imported.alias + "'");
                    if (context.module_aliases.count(imported.alias) || context.standard_module_aliases.count(imported.alias) ||
                        context.standard_name_aliases.count(imported.alias))
                        fail(imported.location, "duplicate imported name '" + imported.alias + "'");
                    context.imported_symbols[imported.alias] = symbol;
                }
            }
        }
        std::set<std::string> locals;
        for (auto& statement : program.statements) {
            if (statement.kind != Stmt::Kind::Import)
                rewrite_statement(statement, context, locals, true);
        }
    }

    static const Symbol& find_module_member(const ModuleRecord& module, const std::string& name, Location location) {
        auto found = module.symbols.find(name);
        if (found == module.symbols.end()) fail(location, "module has no public member '" + name + "'");
        if (name.front() == '_') fail(location, "module member '" + name + "' is private");
        return found->second;
    }

    static bool is_identifier_character(unsigned char ch) {
        return std::isalnum(ch) || ch == '_' || ch >= 128;
    }

    void rewrite_type(std::string& type, const Context& context, Location location) {
        static const std::set<std::string> type_words = {
            "number", "decimal", "text", "bool", "void", "list", "set", "tuple", "hashmap", "of", "to"
        };
        std::string result;
        auto identifier_end = [&](size_t start) {
            while (start < type.size() && is_identifier_character(type[start])) ++start;
            return start;
        };
        for (size_t i = 0; i < type.size();) {
            if (!is_identifier_character(type[i])) {
                result += type[i++];
                continue;
            }
            auto end = identifier_end(i);
            auto name = type.substr(i, end - i);
            const Symbol* symbol = nullptr;
            if (end < type.size() && type[end] == '.') {
                auto imported = context.module_aliases.find(name);
                if (imported == context.module_aliases.end())
                    fail(location, "unknown module alias '" + name + "' in type");
                auto member_end = identifier_end(end + 1);
                name = type.substr(end + 1, member_end - end - 1);
                symbol = &find_module_member(*imported->second, name, location);
                end = member_end;
            } else if (!type_words.count(name)) {
                symbol = context.find_symbol(name);
                if (!symbol && context.owner) fail(location, "unknown type '" + name + "'");
            }
            if (symbol && symbol->kind != SymbolKind::Object)
                fail(location, "'" + name + "' is not an object type");
            result += symbol ? symbol->internal_name : name;
            i = end;
        }
        type = std::move(result);
    }

    std::string resolve_name(const std::string& name, const Context& context,
                             const std::set<std::string>& locals, Location location, bool callee = false) {
        if (locals.count(name)) return name;
        if (auto symbol = context.find_symbol(name)) return symbol->internal_name;
        auto standard = context.standard_name_aliases.find(name);
        if (standard != context.standard_name_aliases.end()) return standard->second;

        // Calls to compiler built-ins are available in every source file.
        static const std::set<std::string> builtins = {
            "len", "set", "union", "intersection", "difference", "first", "last", "reversed",
            "enumerate", "map", "filter", "reduce", "input", "read_file", "write_file",
            "append_file", "number", "decimal", "keys"
        };
        if (context.owner && !(callee && builtins.count(name)))
            fail(location, std::string(callee ? "unknown function '" : "unknown variable '") + name + "'");
        return name;
    }

    void rewrite_expr(Expr& expression, const Context& context,
                      const std::set<std::string>& locals, bool callee = false) {
        using K = Expr::Kind;
        if (expression.kind == K::Name) {
            expression.value = resolve_name(expression.value, context, locals, expression.location, callee);
            return;
        }
        if (expression.kind == K::Member && expression.children[0]->kind == K::Name) {
            auto& base = *expression.children[0];
            if (!locals.count(base.value)) {
                auto imported = context.module_aliases.find(base.value);
                if (imported != context.module_aliases.end()) {
                    const auto& symbol = find_module_member(*imported->second, expression.value, expression.location);
                    expression.kind = K::Name;
                    expression.value = symbol.internal_name;
                    expression.children.clear();
                    return;
                }
                auto standard = context.standard_module_aliases.find(base.value);
                if (standard != context.standard_module_aliases.end()) {
                    base.value = standard->second;
                    return;
                }
            }
        }
        for (size_t i = 0; i < expression.children.size(); ++i) {
            if (auto& child = expression.children[i])
                rewrite_expr(*child, context, locals, expression.kind == K::Call && i == 0);
        }
    }

    void rewrite_interpolation(Expr& expression, const Context& context, const std::set<std::string>& locals) {
        auto& text = expression.value;
        for (size_t start = text.find('{'); start != std::string::npos; start = text.find('{', start)) {
            auto end = text.find('}', start + 1);
            if (end == std::string::npos) return;
            auto name = resolve_name(text.substr(start + 1, end - start - 1), context, locals, expression.location);
            text.replace(start + 1, end - start - 1, name);
            start += name.size() + 2;
        }
    }

    void rewrite_block(std::vector<Stmt>& body, const Context& context, std::set<std::string> locals) {
        for (auto& statement : body) rewrite_statement(statement, context, locals, false);
    }

    void rewrite_function(Stmt& function, const Context& context, std::set<std::string> locals = {}) {
        rewrite_type(function.return_type, context, function.location);
        locals.insert(function.names.begin(), function.names.end());
        for (auto& parameter : function.parameters)
            rewrite_type(parameter.type, context, parameter.location);
        rewrite_block(function.body, context, std::move(locals));
    }

    void rewrite_statement(Stmt& statement, const Context& context,
                           std::set<std::string>& locals, bool top_level) {
        using K = Stmt::Kind;
        if (statement.kind == K::Import)
            fail(statement.location, "Tell imports must be at top level");

        if (top_level && context.owner) {
            auto own = context.owner->symbols.find(statement.name);
            if (own != context.owner->symbols.end() &&
                (statement.kind == K::Let || statement.kind == K::Object ||
                 statement.kind == K::Function || statement.kind == K::ForeignFunction))
                statement.name = own->second.internal_name;
        }
        if (statement.kind == K::Function) {
            rewrite_function(statement, context);
            return;
        }
        if (statement.kind == K::ForeignFunction) return;
        if (statement.kind == K::Object) {
            std::set<std::string> members{"self"};
            for (const auto& section : statement.body)
                for (const auto& member : section.body)
                    members.insert(member.name);
            for (auto& section : statement.body) {
                for (auto& member : section.body) {
                    if (member.kind == K::Let) {
                        rewrite_type(member.type, context, member.location);
                        if (member.expression) rewrite_expr(*member.expression, context, {});
                    } else if (member.kind == K::Function) {
                        rewrite_function(member, context, members);
                    }
                }
            }
            return;
        }

        if (statement.kind == K::Let) rewrite_type(statement.type, context, statement.location);
        if (statement.expression) {
            if (statement.kind == K::Say && statement.expression->kind == Expr::Kind::String)
                rewrite_interpolation(*statement.expression, context, locals);
            else rewrite_expr(*statement.expression, context, locals);
        }
        if (statement.target) rewrite_expr(*statement.target, context, locals);

        if (statement.kind == K::Let) {
            statement.module_global = top_level && context.owner;
            if (!statement.module_global) locals.insert(statement.name);
        } else if (statement.kind == K::Unpack) {
            locals.insert(statement.names.begin(), statement.names.end());
        } else if (statement.kind == K::Set) {
            if (!statement.names.empty()) {
                for (auto& name : statement.names)
                    name = resolve_name(name, context, locals, statement.location);
            } else if (!statement.target) {
                statement.name = resolve_name(statement.name, context, locals, statement.location);
            } else if (statement.target->kind == Expr::Kind::Name) {
                statement.name = statement.target->value;
                statement.target.reset();
            }
        }

        auto body_locals = locals;
        if (statement.kind == K::For)
            body_locals.insert(statement.names.begin(), statement.names.end());
        rewrite_block(statement.body, context, std::move(body_locals));
        for (auto& branch : statement.branches) {
            auto branch_locals = locals;
            if (statement.kind == K::Try) branch_locals.insert("error_message");
            rewrite_statement(branch, context, branch_locals, false);
        }
    }

    void append(Program& program, const std::map<size_t, ModuleRecord*>& dependencies, Program& output) {
        for (size_t i = 0; i < program.statements.size(); ++i) {
            auto found = dependencies.find(i);
            if (found == dependencies.end()) {
                output.statements.push_back(std::move(program.statements[i]));
            } else {
                auto& dependency = *found->second;
                if (dependency.emitted) continue;
                dependency.emitted = true;
                append(dependency.program, dependency.dependencies, output);
            }
        }
    }

public:
    Program resolve(Program program, const std::string& source_path) {
        if (!source_path.empty()) {
            std::error_code error;
            root_path = fs::canonical(source_path, error).string();
        }
        std::map<size_t, ModuleRecord*> dependencies;
        prepare(program, nullptr, source_path, dependencies);
        Program output;
        append(program, dependencies, output);
        return output;
    }
};
} // namespace

Program resolve_imports(Program program, const std::string& source_path) {
    return Loader().resolve(std::move(program), source_path);
}
} // namespace tell
