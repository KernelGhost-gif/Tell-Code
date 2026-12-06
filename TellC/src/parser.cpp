#include "parser_internal.hpp"
#include <cctype>
#include <string_view>
#include <utility>
#if defined(__aarch64__) && defined(__ARM_NEON)
#include <arm_neon.h>
#endif

namespace tell {
namespace {
std::string lower(std::string s) { for (char& c : s) c=static_cast<char>(std::tolower(static_cast<unsigned char>(c))); return s; }
enum class Scan { Word, Digits, Spaces, Comment, StringText };

template<Scan scan>
bool stops(unsigned char c, unsigned char quote) {
    if constexpr (scan == Scan::Word) return !(std::isalnum(c) || c == '_' || c >= 128);
    if constexpr (scan == Scan::Digits) return !std::isdigit(c);
    if constexpr (scan == Scan::Spaces) return c != ' ' && c != '\t';
    if constexpr (scan == Scan::Comment) return c == '\n';
    return c == quote || c == '\\' || c == '\n';
}

#if defined(__aarch64__) && defined(__ARM_NEON)
template<Scan scan>
uint8x16_t stop_lanes(uint8x16_t bytes, unsigned char quote) {
    const auto equal = [&](unsigned char c) { return vceqq_u8(bytes, vdupq_n_u8(c)); };
    if constexpr (scan == Scan::Comment) {
        return equal('\n');
    } else if constexpr (scan == Scan::StringText) {
        return vorrq_u8(equal(quote), vorrq_u8(equal('\\'), equal('\n')));
    } else if constexpr (scan == Scan::Spaces) {
        return vmvnq_u8(vorrq_u8(equal(' '), equal('\t')));
    } else {
        const auto digits = vcleq_u8(vsubq_u8(bytes, vdupq_n_u8('0')), vdupq_n_u8(9));
        if constexpr (scan == Scan::Digits) {
            return vmvnq_u8(digits);
        } else {
            const auto folded = vorrq_u8(bytes, vdupq_n_u8(0x20));
            const auto letters = vcleq_u8(vsubq_u8(folded, vdupq_n_u8('a')), vdupq_n_u8(25));
            const auto high = vcgeq_u8(bytes, vdupq_n_u8(128));
            return vmvnq_u8(vorrq_u8(vorrq_u8(digits, letters), vorrq_u8(equal('_'), high)));
        }
    }
}
#endif

template<Scan scan>
size_t scan_run(const std::string& source, size_t i, unsigned char quote = 0) {
#if defined(__aarch64__) && defined(__ARM_NEON)
    // Short runs are common, so handle the first few bytes without NEON setup.
    if constexpr (scan == Scan::Word || scan == Scan::Digits || scan == Scan::Spaces) {
        for (unsigned checked = 0; checked < 4; ++checked, ++i) {
            if (i == source.size() || stops<scan>(source[i], quote)) return i;
        }
    }
    const auto* bytes = reinterpret_cast<const uint8_t*>(source.data());
    for (; source.size() - i >= 16; i += 16) {
        const auto stop = stop_lanes<scan>(vld1q_u8(bytes + i), quote);
#if !defined(__AARCH64EB__)
        // Pack each all-zero or all-one lane into a nibble, then locate the
        // first byte that belongs to the next token or string escape.
        const auto nibbles = vshrn_n_u16(vreinterpretq_u16_u8(stop), 4);
        const uint64_t mask = vget_lane_u64(vreinterpret_u64_u8(nibbles), 0);
        if (mask) return i + static_cast<size_t>(__builtin_ctzll(mask) / 4);
#else
        if (vmaxvq_u8(stop)) break;
#endif
    }
#endif
    while (i < source.size() && !stops<scan>(source[i], quote)) ++i;
    return i;
}

std::vector<Token> lex(const std::string& source, const std::shared_ptr<const std::string>& file) {
    std::vector<Token> tokens;
    size_t i = 0, line = 1, column = 1;
    while (i < source.size()) {
        const unsigned char c = source[i];
        const Location location{line, column, file};
        const size_t start = i;
        if (c == '\r') {
            ++i;
            continue;
        }
        if (c == '\n') {
            tokens.push_back({"\n", location, Token::Symbol});
            ++i;
            ++line;
            column = 1;
            continue;
        }
        if (c == ' ' || c == '\t') {
            i = scan_run<Scan::Spaces>(source, i + 1);
        } else if (c == '#') {
            i = scan_run<Scan::Comment>(source, i + 1);
        } else if (std::isalpha(c) || c == '_' || c >= 128) {
            i = scan_run<Scan::Word>(source, i + 1);
            tokens.push_back({source.substr(start, i - start), location, Token::Word});
        } else if (std::isdigit(c)) {
            i = scan_run<Scan::Digits>(source, i + 1);
            if (i + 1 < source.size() && source[i] == '.' &&
                std::isdigit(static_cast<unsigned char>(source[i + 1])))
                i = scan_run<Scan::Digits>(source, i + 2);
            tokens.push_back({source.substr(start, i - start), location, Token::Number});
        } else if (c == '\'' || c == '"') {
            ++i;
            std::string value;
            for (;;) {
                const size_t text = i;
                i = scan_run<Scan::StringText>(source, i, c);
                value.append(source, text, i - text);
                if (i == source.size() || source[i] == '\n')
                    throw Error(location, "unterminated string");
                if (source[i++] == c) break;
                if (i == source.size() || source[i] == '\n')
                    throw Error(location, "unterminated string");
                switch (const char escaped = source[i++]) {
                    case 'n': value += '\n'; break;
                    case 't': value += '\t'; break;
                    case 'r': value += '\r'; break;
                    case '\\': case '\'': case '"': value += escaped; break;
                    default: throw Error(location, "unsupported string escape");
                }
            }
            tokens.push_back({std::move(value), location, Token::String});
        } else {
            ++i;
            if (i < source.size()) {
                const char next = source[i];
                if ((next == '=' && (c == '=' || c == '!' || c == '<' || c == '>')) ||
                    (next == c && (c == '*' || c == '/' || c == '&' || c == '|' || c == '<' || c == '>')))
                    ++i;
            }
            tokens.push_back({source.substr(start, i - start), location, Token::Symbol});
        }
        column += i - start;
    }
    tokens.push_back({"", {line, column, file}, Token::End});
    return tokens;
}
class Parser {
    std::vector<Token> t; size_t p=0;
    std::vector<PreparedExpression> prepared;
    size_t next_prepared = 0;
    const Token& peek() const {return t[p];}
    bool is(std::string_view s) const {
        const auto& token = peek();
        if ((token.kind != Token::Word && token.kind != Token::Symbol) || token.text.size() != s.size())
            return false;
        for (size_t i = 0; i < s.size(); ++i)
            if (std::tolower(static_cast<unsigned char>(token.text[i])) != static_cast<unsigned char>(s[i]))
                return false;
        return true;
    }
    bool take(std::string_view s) {if(is(s)){++p;return true;}return false;}
    Token get(){return std::move(t[p++]);}
    void expect(std::string_view s){if(!take(s)) throw Error(peek().loc,"expected '"+std::string(s)+"'");}
    std::string name(){if(peek().kind!=Token::Word) throw Error(peek().loc,"expected identifier"); return get().text;}
    std::string dotted_name(){std::string value=name();while(take("."))value+="."+name();return value;}
    std::string type_name() {
        auto value = name();
        if (take(".")) return value + "." + name();
        auto canonical = lower(value);
        if (canonical == "list" || canonical == "vector" || canonical == "set") {
            expect("of");
            auto element = type_name();
            if (element == "void") throw Error(peek().loc, "collection element type cannot be void");
            return (canonical == "set" ? "set of " : "list of ") + element;
        }
        if (canonical == "tuple") {
            expect("of");
            expect("(");
            std::string type = "tuple of (";
            if (!is(")")) {
                do {
                    if (type.back() != '(') type += ", ";
                    auto element = type_name();
                    if (element == "void") throw Error(peek().loc, "tuple element type cannot be void");
                    type += element;
                } while (take(",") && !is(")"));
            }
            expect(")");
            return type + ")";
        }
        if (canonical == "hashmap") {
            expect("of");
            auto key_location = peek().loc;
            auto key = lower(name());
            if (key != "text" && key != "number" && key != "bool" && key != "decimal")
                throw Error(key_location, "hashmap key type must be text, number, bool, or decimal");
            expect("to");
            auto element_location = peek().loc;
            auto element = type_name();
            if (element == "void") throw Error(element_location, "hashmap value type cannot be void");
            return "hashmap of " + key + " to " + element;
        }
        if (canonical == "text" || canonical == "number" || canonical == "decimal" ||
            canonical == "bool" || canonical == "void") return canonical;
        return value;
    }
    // A phrase is a name only when followed by a call. Operator words still
    // delimit expressions, for example in "value and ready()".
    std::string call_name(std::string value) {
        size_t end = p;
        while (t[end].kind == Token::Word && !prec(lower(t[end].text))) ++end;
        if (t[end].kind == Token::Symbol && t[end].text == "(") {
            while (p < end) value += " " + name();
        }
        return value;
    }
    void separators(){while(take("\n")||take(";")) {}}
    void end(){if(peek().kind==Token::End) return; if(!is("\n")&&!is(";")) throw Error(peek().loc,"expected newline or ';' after statement"); separators();}
    std::unique_ptr<Expr> node(Expr::Kind k, Token a) { auto e=std::make_unique<Expr>(); e->kind=k;e->location=a.loc;e->value=a.text;return e; }
    int prec(const std::string& s){if(s=="or"||s=="||")return 1;if(s=="and"||s=="&&")return 2;if(s=="is"||s=="equal"||s=="="||s=="=="||s=="!="||s=="<"||s==">"||s=="<="||s==">="||s=="in")return 3;if(s=="|")return 4;if(s=="^")return 5;if(s=="&")return 6;if(s=="<<"||s==">>")return 7;if(s=="+"||s=="-"||s=="plus"||s=="minus")return 8;if(s=="*"||s=="/"||s=="//"||s=="%"||s=="times")return 9;if(s=="**")return 11;return 0;}
    std::unique_ptr<Expr> expr(int min=1){
        if (min == 1) {
            while (next_prepared < prepared.size() && prepared[next_prepared].first < p)
                ++next_prepared;
            if (next_prepared < prepared.size() && prepared[next_prepared].first == p) {
                auto& expression = prepared[next_prepared++];
                p = expression.end;
                return std::move(expression.tree);
            }
        }
        Token a=get(); std::unique_ptr<Expr> x;
        auto w=lower(a.text);
        if(a.kind==Token::Number) x=node(Expr::Kind::Number,a);
        else if(a.kind==Token::String) x=node(Expr::Kind::String,a);
        else if(w=="true"||w=="false") x=node(Expr::Kind::Boolean,a);
        else if(w=="nothing"||w=="null"||w=="nil") x=node(Expr::Kind::Nothing,a);
        else if(w=="not"||w=="!"||w=="~"||w=="-"||w=="+") {x=node(Expr::Kind::Unary,a);x->children.push_back(expr(10));}
        else if (a.text == "(") {
            x = node(Expr::Kind::Tuple, a);
            if (!take(")")) {
                auto first = expr();
                if (take(",")) {
                    x->children.push_back(std::move(first));
                    while (!is(")")) {
                        x->children.push_back(expr());
                        if (!take(",")) break;
                    }
                } else x = std::move(first);
                expect(")");
            }
        }
        else if(a.text=="["){x=node(Expr::Kind::List,a);if(!take("]")){do{x->children.push_back(expr());}while(take(","));expect("]");}}
        else if (a.kind == Token::Symbol && a.text == "{") {
            x = node(Expr::Kind::Hashmap, a);
            auto skip_newlines = [&] { while (take("\n")) {} };
            skip_newlines();
            if (!is("}")) {
                x->children.push_back(expr());
                if (!is(":")) x->kind = Expr::Kind::Set;
                while (true) {
                    if (x->kind == Expr::Kind::Hashmap) {
                        expect(":");
                        skip_newlines();
                        x->children.push_back(expr());
                    }
                    skip_newlines();
                    if (!take(",")) break;
                    skip_newlines();
                    if (is("}")) break;
                    x->children.push_back(expr());
                }
            }
            expect("}");
        }
        else if(a.kind==Token::Word) { a.text=call_name(a.text); x=node(Expr::Kind::Name,a); }
        else throw Error(a.loc,"expected expression");
        for(;;){
            if(is("(")){Token op=get();auto n=node(Expr::Kind::Call,op);n->children.push_back(std::move(x));if(!take(")")){do{n->children.push_back(expr());}while(take(","));expect(")");}x=std::move(n);continue;}
            if (is("[")) {
                Token op = get();
                auto n = node(Expr::Kind::Index, op);
                n->children.push_back(std::move(x));
                n->children.push_back(is(":") ? nullptr : expr());
                if (take(":")) {
                    n->kind = Expr::Kind::Slice;
                    n->children.push_back(is(":") || is("]") ? nullptr : expr());
                    n->children.push_back(take(":") && !is("]") ? expr() : nullptr);
                }
                expect("]");
                x = std::move(n);
                continue;
            }
            if(is(".") && p+1<t.size() && t[p+1].kind==Token::Word){Token op=get();op.text=call_name(name());auto n=node(Expr::Kind::Member,op);n->children.push_back(std::move(x));x=std::move(n);continue;}
            if(is("times") && p+1<t.size() && t[p+1].text==":") break;
            int bp=prec(lower(peek().text));if(bp<min||bp==0)break;Token op=get();
            auto word=lower(op.text);
            if(word=="is") { if(take("not")){expect("equal");expect("to");op.text="!=";} else {if(take("equal")) expect("to");op.text="==";} }
            else if(word=="equal") {expect("to");op.text="==";}
            else if(word=="plus") op.text="+"; else if(word=="minus") op.text="-"; else if(word=="times") op.text="*";
            auto n=node(Expr::Kind::Binary,op);n->children.push_back(std::move(x));n->children.push_back(expr(bp+(op.text=="**"?0:1)));x=std::move(n);
        } return x;
    }
    std::vector<Stmt> body(const std::string& until, bool branches=false){std::vector<Stmt> out;separators();while(peek().kind!=Token::End&&!is("end")&&!(branches&&(is("otherwise")||is("else")))) out.push_back(statement()); if(peek().kind==Token::End) throw Error(peek().loc,"expected end "+until); return out;}
    Stmt statement(){Token first=peek();Stmt s{};s.location=first.loc;
        if(is("use") && p+2<t.size() && lower(t[p+1].text)=="the" && lower(t[p+2].text)=="module"){
            expect("use");
            expect("the");expect("module");
            if(peek().kind!=Token::String) throw Error(peek().loc,"expected module path string");
            s.kind=Stmt::Kind::Import;s.import_local_file=true;s.import_module=get().text;
            if(take("as"))s.import_alias=name();
            take(".");end();return s;
        }
        if(take("import")){
            s.kind=Stmt::Kind::Import;
            if(peek().kind==Token::String){s.import_local_file=true;s.import_module=get().text;}
            else s.import_module=dotted_name();
            if(take("as"))s.import_alias=name();
            else if(!s.import_local_file && s.import_module=="math")s.import_alias="math";
            end();return s;
        }
        if(take("from")){
            s.kind=Stmt::Kind::Import;
            if(peek().kind==Token::String){s.import_local_file=true;s.import_module=get().text;}
            else s.import_module=dotted_name();
            expect("import");
            do {
                ImportName imported;
                imported.location=peek().loc;
                imported.name=name();
                imported.alias=take("as")?name():imported.name;
                s.imported_names.push_back(std::move(imported));
            } while(take(","));
            end();return s;
        }
        if(take("extern")){
            s.kind=Stmt::Kind::ForeignFunction;
            s.foreign_language=lower(name());
            if(s.foreign_language!="c" && s.foreign_language!="cpp" && s.foreign_language!="swift") throw Error(first.loc,"expected foreign language c, cpp, or swift");
            expect("function"); s.name=name(); expect("(");
            auto foreign_type=[&](bool allow_void) { Token tok=peek(); auto type=lower(name());
                if(type!="int32" && type!="int64" && type!="float32" && type!="float64" && !(allow_void && type=="void"))
                    throw Error(tok.loc,"expected C ABI type int32, int64, float32, float64" + std::string(allow_void ? ", or void" : ""));
                return type;
            };
            if(!take(")")){ do { ForeignParameter param; param.location=peek().loc; param.type=foreign_type(false); param.name=name(); s.foreign_parameters.push_back(std::move(param)); } while(take(",")); expect(")"); }
            expect("returns"); s.type=foreign_type(true); s.foreign_symbol=s.name;
            if(take("as")){if(peek().kind!=Token::String) throw Error(peek().loc,"expected foreign symbol string"); s.foreign_symbol=get().text; if(s.foreign_symbol.empty()) throw Error(first.loc,"foreign symbol must not be empty");}
            end();return s;
        }
        if(take("let")){s.kind=Stmt::Kind::Let;s.constant=take("constant");
            if (p+1<t.size() && t[p+1].text==",") {
                s.kind=Stmt::Kind::Unpack;
                do { s.names.push_back(name()); } while(take(","));
                expect("be"); s.expression=expr(); end(); return s;
            }
            s.type=type_name();if(s.type=="void")throw Error(first.loc,"variable type cannot be void");s.instance_member=take("self");s.name=name();expect("be");s.expression=expr();end();return s;}
        if (take("set")) {
            s.kind = Stmt::Kind::Set;
            auto target = peek();
            s.name = name();
            if (take(",")) {
                s.names.push_back(s.name);
                do { s.names.push_back(name()); } while(take(","));
            } else if (is("[") || is(".")) {
                s.target = node(Expr::Kind::Name, target);
                while (is("[") || is(".")) {
                    auto selector = get();
                    auto access = node(selector.text == "[" ? Expr::Kind::Index : Expr::Kind::Member, selector);
                    access->children.push_back(std::move(s.target));
                    if (access->kind == Expr::Kind::Index) {
                        access->children.push_back(expr());
                        expect("]");
                    } else {
                        access->value = name();
                    }
                    s.target = std::move(access);
                }
            }
            expect("to");
            s.expression = expr();
            end();
            return s;
        }
        if(take("add") || take("remove")){s.kind=lower(first.text)=="add"?Stmt::Kind::Add:Stmt::Kind::Remove;s.expression=expr();expect(s.kind==Stmt::Kind::Add?"to":"from");s.target=expr();end();return s;}
        if(take("say")||take("show")||take("print")){s.kind=Stmt::Kind::Say;s.expression=expr();end();return s;}
        if(take("return")||take("give")){s.kind=Stmt::Kind::Return;if(lower(first.text)=="give")expect("back");if(!is("\n")&&!is(";")&&peek().kind!=Token::End)s.expression=expr();end();return s;}
        if(take("raise")){expect("an");expect("error");expect("saying");s.kind=Stmt::Kind::Raise;s.expression=expr();end();return s;}
        if(take("try")){s.kind=Stmt::Kind::Try;expect(":");end();separators();
            while(peek().kind!=Token::End && !is("end") && !(is("if") && p+1<t.size() && lower(t[p+1].text)=="something")) s.body.push_back(statement());
            if(is("if")){expect("if");expect("something");expect("goes");expect("wrong");expect(":");end();Stmt handler{};handler.kind=Stmt::Kind::Else;handler.location=first.loc;handler.body=body("try");s.branches.push_back(std::move(handler));}
            expect("end");expect("try");take(".");end();return s;}
        if(take("switch")){
            s.kind=Stmt::Kind::Switch;s.expression=expr();expect(":");end();
            size_t case_column=peek().loc.column;
            if(peek().kind==Token::End || case_column<=first.loc.column || !is("if"))
                throw Error(peek().loc,"expected an indented switch case");
            while(peek().kind!=Token::End && peek().loc.column>first.loc.column){
                Token start=peek();
                if(start.loc.column!=case_column || !take("if")) throw Error(start.loc,"expected switch case at the same indentation");
                expect("it");expect("is");Stmt arm{};arm.kind=Stmt::Kind::Case;arm.location=start.loc;arm.expression=expr();expect(":");
                if(peek().kind!=Token::End && !is("\n") && !is(";")) arm.body.push_back(statement());
                else { end(); while(peek().kind!=Token::End && peek().loc.column>case_column) arm.body.push_back(statement()); }
                if(arm.body.empty()) throw Error(start.loc,"switch case requires a body");
                s.branches.push_back(std::move(arm));
            }
            if(is("end") && peek().loc.column==first.loc.column && p+1<t.size() && lower(t[p+1].text)=="switch") {get();get();take(".");end();}
            return s;
        }
        if(take("if")){s.kind=Stmt::Kind::If;s.expression=expr();expect(":");end();s.body=body("if",true);while(is("otherwise")||is("else")){Token b=get();Stmt branch{};branch.location=b.loc;if(take("if")){branch.kind=Stmt::Kind::ElseIf;branch.expression=expr();}else branch.kind=Stmt::Kind::Else;expect(":");end();branch.body=body("if",true);s.branches.push_back(std::move(branch));if(s.branches.back().kind==Stmt::Kind::Else)break;}expect("end");expect("if");take(".");end();return s;}
        if(take("for")){expect("each");s.kind=Stmt::Kind::For;do{s.names.push_back(name());}while(take(","));s.name=s.names.front();expect("in");s.expression=expr();expect(":");end();s.body=body("for");expect("end");expect("for");take(".");end();return s;}
        if(take("break")){s.kind=Stmt::Kind::Break;end();return s;}
        if(take("continue")){s.kind=Stmt::Kind::Continue;end();return s;}
        if(take("repeat")){s.kind=Stmt::Kind::Repeat;s.expression=expr();expect("times");expect(":");end();s.body=body("repeat");expect("end");expect("repeat");take(".");end();return s;}
        if(take("while")){s.kind=Stmt::Kind::While;s.expression=expr();expect(":");end();s.body=body("while");expect("end");expect("while");take(".");end();return s;}
        if(take("object")){
            s.kind=Stmt::Kind::Object;s.name=name();expect(":");end();
            bool own_seen=false, others_seen=false;
            while(!is("end")){
                if(peek().kind==Token::End) throw Error(peek().loc,"expected end object");
                Token section_token=peek(); Stmt section{};section.kind=Stmt::Kind::AccessSection;section.location=section_token.loc;
                if(take("own")){if(own_seen)throw Error(section_token.loc,"duplicate own section");own_seen=true;section.name="own";}
                else if(take("others")){if(others_seen)throw Error(section_token.loc,"duplicate others section");others_seen=true;section.name="others";}
                else throw Error(peek().loc,"expected own or others section");
                expect(":");end();
                while(!is("own")&&!is("others")&&!is("end")&&peek().kind!=Token::End){
                    auto member=statement();if(member.kind!=Stmt::Kind::Let && member.kind!=Stmt::Kind::Function) throw Error(member.location,"object sections only allow fields and methods");section.body.push_back(std::move(member));
                }
                s.body.push_back(std::move(section));
            }
            expect("end");expect("object");take(".");end();return s;
        }
        if(take("to")){
            s.kind=Stmt::Kind::Function;s.name=name();
            while(peek().kind==Token::Word && !is("with") && !is("out")) { s.name+=" "+name(); }
            if(take("(")){
                if(!take(")")){do{Parameter param;param.location=peek().loc;param.type=type_name();if(param.type=="void")throw Error(param.location,"parameter type cannot be void");expect(":");param.name=name();s.names.push_back(param.name);s.parameters.push_back(std::move(param));}while(take(","));expect(")");}
            } else if(take("with")){do{s.names.push_back(name());}while(take("and")||take(","));}
            if(take("out")) s.return_type=type_name();
            expect(":");end();s.body=body("function");expect("end");expect("function");take(".");end();return s;
        }
        s.kind=Stmt::Kind::Expression;s.expression=expr();end();return s;
    }
public:
    Parser(std::vector<Token> tokens, std::vector<PreparedExpression> expressions)
        : t(std::move(tokens)), prepared(std::move(expressions)) {}
    Program parse(){Program result;separators();while(peek().kind!=Token::End) result.statements.push_back(statement());return result;}
};
}
Program parse_tokens(std::vector<Token> tokens, std::vector<PreparedExpression> expressions){
    return Parser(std::move(tokens), std::move(expressions)).parse();
}
Program parse(const std::string& source){return parse_tokens(lex(source, {}));}
Program parse(const std::string& source, const std::string& filename){
    return parse_tokens(lex(source, std::make_shared<const std::string>(filename)));
}
}
