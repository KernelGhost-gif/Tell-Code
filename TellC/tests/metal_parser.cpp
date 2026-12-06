#include "tell/metal_parser.hpp"
#include <algorithm>
#include <filesystem>
#include <fstream>
#include <future>
#include <iostream>
#include <iterator>
#include <sstream>

// Compare the complete AST as well as errors and locations across both paths.
void expr(std::ostream& o, const tell::Expr* e) {
    if (!e) { o << "null;"; return; }
    o << int(e->kind) << ':' << e->location.line << ':' << e->location.column << ':' << e->value.size() << ':' << e->value << '[';
    for (auto& child : e->children) expr(o, child.get());
    o << ']';
}
void stmts(std::ostream& o, const std::vector<tell::Stmt>& ss) {
    for (auto& s : ss) {
        auto str = [&](const std::string& x) { o << x.size() << ':' << x; };
        o << int(s.kind) << ':' << s.location.line << ':' << s.location.column << ':';
        str(s.name); for (auto& n : s.names) str(n); o << ';';
        for (auto& p : s.parameters) { str(p.type); str(p.name); o << p.location.line << ':' << p.location.column << ';'; }
        str(s.return_type); o << s.instance_member; str(s.foreign_language); str(s.foreign_symbol);
        for (auto& p : s.foreign_parameters) { str(p.type); str(p.name); o << p.location.line << ':' << p.location.column << ';'; }
        str(s.import_module); str(s.import_alias); o << s.import_local_file;
        for (auto& n : s.imported_names) { str(n.name); str(n.alias); o << n.location.line << ':' << n.location.column << ';'; }
        o << s.module_global << s.constant; str(s.type); expr(o, s.expression.get()); expr(o, s.target.get());
        o << '{'; stmts(o, s.body); o << "}{"; stmts(o, s.branches); o << '}';
    }
}
template<typename Parse>
std::string result(Parse parse) {
    std::ostringstream out;
    try { auto p = parse(); stmts(out, p.statements); }
    catch (const tell::Error& e) { out << "error:" << e.location.line << ':' << e.location.column << ':' << e.what(); }
    return out.str();
}

std::string result(const std::string& source, bool metal) {
    return result([&] { return metal ? tell::parse_metal(source) : tell::parse(source); });
}

int main(int argc, char** argv) {
    try {
        std::vector<std::string> cases = {
            "",
            "# comment\r\nlet number x be 123\n",
            "say \"a\\n#1\"\n",
            "say 'unterminated\n",
            "say \"bad\\q\"\n",
            "let number café be 2\n",
            "say 3.14 + 12\n",
            R"(SaY 'a\"b\'c\\d\te\rf\ng')",
            "say '\\\nSay 1",
            "say 1\r 2 # before LF\r\n",
            "say (\r",
            "say (\n\n",
            "\n\n\r",
            "say \"\";say 11//2<<1>=4&&2**3!=7||4>>1<=2",
            std::string(8192, ' ') + "say 'end'\r\n\nsay 2",
            std::string(4096, ';'),
        };
        cases.push_back(R"(let number precedence be -2 ** 3 ** 2 + +4 times 5
let number nested be (a[2 * (3 + 4)] + b[1][2]) << 1
let bool comparison be not a[4] or (b + 1 >= 5 and true)
let list of number empty be []
let number words be a PLUS b MiNuS c TIMES d
set target[1] to 4 + source[3]
say 2 ** -3 ** 4
say a[1:2]
say f(2 + 3)
say 2 + (3, 4)
)");
        cases.push_back("say 3 + )");
        cases.push_back("say 2 times \":\"");
        std::string long_expression = "say 0";
        for (unsigned i = 0; i < 64; ++i) long_expression += " + 1";
        cases.push_back(std::move(long_expression));
        std::string line_boundaries;
        for (size_t padding = 0; padding < 32; ++padding)
            line_boundaries += std::string(padding, ' ') + "say 3.5; say 'a#b' # comment\r\n";
        cases.push_back(std::move(line_boundaries));
        // Put the stopping byte in each NEON lane and across the scalar tail.
        std::string scan_boundaries;
        for (size_t length = 12; length <= 44; ++length) {
            scan_boundaries += std::string(length, ' ') + "\t\rlet number café_" +
                std::string(length, 'a') + " be " + std::string(length, '0') + "1." +
                std::string(length, '2') + " # " + std::string(length, 'c') + "\r\n";
            scan_boundaries += "say \"" + std::string(length, 'x') + "\\t" +
                std::string(length, 'y') + "\"\n";
            cases.push_back("say '" + std::string(length, 'x') + "\\q'");
        }
        cases.push_back(std::move(scan_boundaries));
        // A block and its locations must survive across GPU chunk boundaries.
        std::string chunked_block = "while false:\r\n";
        for (unsigned i = 0; i < 7000; ++i)
            chunked_block += "    say (café[1] + 2) * 3 # chunk boundary\r\n";
        chunked_block += "end while\r\nsay 'last line'";
        cases.push_back(std::move(chunked_block));

        std::string comments;
        for (unsigned i = 0; i < 2048; ++i)
            comments += "#" + std::string(100, 'x') + "\n";
        // A later lexical error still takes precedence over an earlier syntax error.
        cases.push_back("say (\n" + comments + "say 'bad\\q'\n" +
                        comments + "say 'unterminated");
        for (int i = 1; i < argc; ++i) for (auto& file : std::filesystem::directory_iterator(argv[i])) {
            if (file.path().extension() != ".tell") continue;
            std::ifstream in(file.path(), std::ios::binary);
            cases.emplace_back(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
        }
        for (size_t i = 0; i < cases.size(); ++i) if (result(cases[i], false) != result(cases[i], true)) {
            std::cerr << "Parser mismatch in case " << i << '\n'; return 1;
        }

        // Queue both jobs before getting either result. Their shared source
        // buffers must remain valid even when the caller's input is destroyed.
        std::string first, second;
        for (size_t i = 0; i < 2048; ++i) {
            first += "say 'alpha\\n'\n";
            second += "say 'beta\\t'\r\nsay 7.4\n";
        }
        const auto first_expected = result(first, false);
        auto first_job = tell::parse_metal_async(first);
        first.assign(first.size(), '#');

        auto second_job = tell::parse_metal_async(second.size(), [&](char* shared, size_t bytes) {
            std::copy_n(second.data(), bytes, shared);
        });
        const std::string invalid = "say 'unterminated";
        auto invalid_job = tell::parse_metal_async(invalid);
        // Dropping the future must not invalidate buffers owned by a pending job.
        tell::parse_metal_async("say 'discarded'");
        if (result([&] { return second_job.get(); }) != result(second, false) ||
            result([&] { return first_job.get(); }) != first_expected ||
            result([&] { return invalid_job.get(); }) != result(invalid, false)) {
            std::cerr << "Parser mismatch in asynchronous calls\n";
            return 1;
        }
    } catch (const std::exception& e) { std::cerr << e.what() << '\n'; return 1; }
}
