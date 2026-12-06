#pragma once
#include <memory>
#include <stdexcept>
#include <string>
#include <vector>

namespace tell {
struct Location {
    size_t line = 1, column = 1;
    std::shared_ptr<const std::string> file;
};
struct Error : std::runtime_error {
    Location location;
    Error(Location loc, const std::string& message) : std::runtime_error(message), location(loc) {}
};
struct Expr {
    enum class Kind { Number, String, Name, Boolean, Nothing, Unary, Binary, Call, Member, Index, Slice, List, Hashmap, Tuple, Set };
    Kind kind;
    Location location;
    std::string value;
    std::vector<std::unique_ptr<Expr>> children;
};
struct Parameter { std::string type; std::string name; Location location; };
struct ForeignParameter { std::string type; std::string name; Location location; };
struct ImportName { std::string name; std::string alias; Location location; };
struct Stmt {
    enum class Kind { Let, Unpack, Set, Add, Remove, Say, Check, Return, Expression, If, ElseIf, Else, Switch, Case, While, Repeat, For, Function, Object, AccessSection, ForeignFunction, Import, Break, Continue, Try, Raise };
    Kind kind;
    Location location;
    std::string name;
    std::vector<std::string> names;
    std::vector<Parameter> parameters;
    std::string return_type;
    bool instance_member = false;
    std::string foreign_language;
    std::string foreign_symbol;
    std::vector<ForeignParameter> foreign_parameters;
    std::string import_module;
    std::string import_alias;
    bool import_local_file = false;
    std::vector<ImportName> imported_names;
    bool module_global = false;
    bool constant = false;
    std::string type;
    std::unique_ptr<Expr> expression;
    std::unique_ptr<Expr> target;
    std::vector<Stmt> body;
    std::vector<Stmt> branches;
};
struct Program { std::vector<Stmt> statements; };
Program parse(const std::string& source);
Program parse(const std::string& source, const std::string& filename);
}
