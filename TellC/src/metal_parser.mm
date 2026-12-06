#include "tell/metal_parser.hpp"
#include "parser_internal.hpp"
#import <Foundation/Foundation.h>
#import <dispatch/dispatch.h>
#import <Metal/Metal.h>
#include <algorithm>
#include <atomic>
#include <cstdint>
#include <cstring>
#include <limits>
#include <mutex>
#include <string_view>
#include <utility>

namespace tell {
namespace {
// Keep the record layout and kind values in sync with the Metal kernel.
enum LexKind : uint32_t {
    Word, Number, String, Symbol, BadEscape, UnterminatedString
};

// A line starts with a header (next source offset, token count, end column).
// Its token records follow in source order. The newline slot pays for the
// header, so even a line made entirely of symbols fits in its source span.
struct LexRecord {
    uint32_t offset, length, column, kind;
};
static_assert(sizeof(LexRecord) == 16);

enum NodeKind : uint32_t {
    NoTree, Numeric, Text, Name, Boolean, Nothing, Unary, Binary, Plus, Minus, Times, Index, EmptyList
};
struct NodeRecord {
    uint32_t kind, left, right;
};
static_assert(sizeof(NodeRecord) == 12);

struct ChunkHeader {
    uint32_t begin, end, stride;
};
static_assert(sizeof(ChunkHeader) == 12);

struct Chunk {
    size_t begin, end, first_line;
};

constexpr uint32_t bytes_per_thread = 16;
constexpr size_t cache_limit = 1024 * 1024;
constexpr size_t max_chunks = 8;
constexpr size_t target_chunk_bytes = 64 * 1024;
// These offsets keep each independently bound input view aligned.
constexpr size_t header_stride = 256;
constexpr size_t source_offset = max_chunks * header_stride;

NSString* const lexer_source = @R"metal(
#include <metal_stdlib>
using namespace metal;

enum Kind : uint { Word, Number, String, Symbol, BadEscape, UnterminatedString };
struct Record { uint offset, length, column, kind; };
struct ChunkHeader { uint begin, end, stride; };

bool digit(uchar c) { return c >= '0' && c <= '9'; }
bool word_start(uchar c) {
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c >= 128;
}
bool pair_symbol(uchar a, uchar b) {
    return (b == '=' && (a == '=' || a == '!' || a == '<' || a == '>')) ||
           (a == b && (a == '*' || a == '/' || a == '&' || a == '|' || a == '<' || a == '>'));
}

// Quotes and comments end at LF, so no lexical state crosses a line.
uint lex_line(device const uchar* source, device Record* records,
              device uchar* decoded, uint size, uint start) {
    uint i = start;
    uint col = 1;
    uint count = 0;
    while (i < size && source[i] != '\n') {
        const uchar c = source[i];
        if (c == '#') {
            const uint comment = i;
            do { ++i; } while (i < size && source[i] != '\n');
            col += i - comment;
            break;
        }
        if (c == '\r' || c == ' ' || c == '\t') {
            ++i;
            col += c != '\r';
            continue;
        }
        const uint offset = i++;
        uint length;
        Kind kind;
        if (word_start(c)) {
            kind = Word;
            while (i < size && (word_start(source[i]) || digit(source[i]))) ++i;
            length = i - offset;
        } else if (digit(c)) {
            kind = Number;
            while (i < size && digit(source[i])) ++i;
            if (i + 1 < size && source[i] == '.' && digit(source[i + 1])) {
                i += 2;
                while (i < size && digit(source[i])) ++i;
            }
            length = i - offset;
        } else if (c == '\'' || c == '"') {
            kind = UnterminatedString;
            length = 0;
            while (i < size && source[i] != '\n') {
                uchar value = source[i++];
                if (value == c) {
                    kind = String;
                    break;
                }
                if (value == '\\') {
                    if (i == size || source[i] == '\n') break;
                    value = source[i++];
                    switch (value) {
                        case 'n': value = '\n'; break;
                        case 'r': value = '\r'; break;
                        case 't': value = '\t'; break;
                        case '\\': case '\'': case '"': break;
                        default: kind = BadEscape; break;
                    }
                    if (kind == BadEscape) break;
                }
                decoded[offset + length++] = value;
            }
        } else {
            kind = Symbol;
            if (i < size && pair_symbol(c, source[i])) ++i;
            length = i - offset;
        }
        records[start + ++count] = {offset, length, col, kind};
        if (kind == BadEscape || kind == UnterminatedString) {
            records[start] = {size, count, col, 0};
            return size;
        }
        col += i - offset;
    }
    const uint next = i < size ? i + 1 : size;
    records[start] = {next, count, col, 0};
    return next;
}

kernel void lex_source(device const ChunkHeader* header [[buffer(0)]],
                       device Record* records [[buffer(1)]],
                       device uchar* decoded [[buffer(2)]],
                       device const uchar* source [[buffer(3)]],
                       uint tid [[thread_position_in_grid]]) {
    const uint size = header->end;
    const uint stride = header->stride;
    uint i = header->begin + tid * stride;
    const uint end = i + min(stride, size - i);
    while (i < end) {
        if (i == 0 || source[i - 1] == '\n')
            i = lex_line(source, records, decoded, size, i);
        else
            ++i;
    }
}

// The expression pass uses token indices for child links. A successful line
// has a plan in its header slot containing the root and token range.
enum NodeKind : uint {
    NoTree, Numeric, Text, Name, Boolean, Nothing, Unary, Binary, Plus, Minus, Times, Index, EmptyList
};
struct Node { uint kind, left, right; };
struct Op { uint token, kind, precedence; };
enum : uint { Group = 32, Subscript = 33, MaxTokens = 48 };

// Pack the exact spelling so the shader classifies each token once per
// expression step. Long identifiers cannot match any expression operator.
constexpr ulong key(constant const char* text) {
    ulong value = 0;
    for (uint i = 0; text[i]; ++i) value = (value << 8) | uchar(text[i]);
    return value;
}

ulong token_key(device const uchar* source, Record token) {
    if ((token.kind != Word && token.kind != Symbol) || token.length > 8) return 0;
    ulong value = 0;
    for (uint i = 0; i < token.length; ++i) {
        uchar c = source[token.offset + i];
        if (c >= 'A' && c <= 'Z') c += 'a' - 'A';
        value = (value << 8) | c;
    }
    return value;
}

Op binary_op(ulong spelling, uint index) {
    switch (spelling) {
        case key("or"): case key("||"): return {index, Binary, 1};
        case key("and"): case key("&&"): return {index, Binary, 2};
        case key("="): case key("=="): case key("!="): case key("<"):
        case key(">"): case key("<="): case key(">="): case key("in"): return {index, Binary, 3};
        case key("|"): return {index, Binary, 4};
        case key("^"): return {index, Binary, 5};
        case key("&"): return {index, Binary, 6};
        case key("<<"): case key(">>"): return {index, Binary, 7};
        case key("+"): case key("-"): return {index, Binary, 8};
        case key("*"): case key("/"): case key("//"): case key("%"): return {index, Binary, 9};
        case key("plus"): return {index, Plus, 8};
        case key("minus"): return {index, Minus, 8};
        case key("times"): return {index, Times, 9};
        case key("**"): return {index, Binary, 11};
        default: return {index, NoTree, 0};
    }
}

void reduce_op(Op op, device Node* nodes, thread uint* values, thread uint& count) {
    uint right = values[--count];
    uint left = op.kind == Unary ? right : values[--count];
    nodes[op.token] = {op.kind, left, right};
    values[count++] = op.token;
}

uint expression_tree(device const uchar* source, device const Record* records,
                     device Node* nodes, uint first, uint end) {
    Op ops[MaxTokens];
    uint values[MaxTokens];
    uint top = 0, count = 0;
    bool operand = true;
    for (uint i = first; i < end; ++i) {
        const Record token = records[i];
        const ulong spelling = token_key(source, token);
        if (operand) {
            uint kind;
            if (token.kind == Number) kind = Numeric;
            else if (token.kind == String) kind = Text;
            else if (spelling == key("true") || spelling == key("false")) kind = Boolean;
            else if (spelling == key("nothing") || spelling == key("null") ||
                     spelling == key("nil")) kind = Nothing;
            else if (spelling == key("not") || spelling == key("!") ||
                     spelling == key("~") || spelling == key("-") ||
                     spelling == key("+")) {
                ops[top++] = {i, Unary, 10};
                continue;
            } else if (spelling == key("(")) {
                ops[top++] = {i, Group, count};
                continue;
            } else if (spelling == key("[") && i + 1 < end && token_key(source, records[i + 1]) == key("]")) {
                kind = EmptyList;
            } else if (token.kind == Word) kind = Name;
            else return 0;
            nodes[i] = {kind, 0, 0};
            values[count++] = i;
            if (kind == EmptyList) ++i;
            operand = false;
        } else if (spelling == key("[")) {
            ops[top++] = {i, Subscript, count};
            operand = true;
        } else if (spelling == key(")") || spelling == key("]")) {
            const uint marker = spelling == key(")") ? Group : Subscript;
            while (top && ops[top - 1].kind < Group) reduce_op(ops[--top], nodes, values, count);
            if (!top || ops[top - 1].kind != marker || count != ops[top - 1].precedence + 1)
                return 0;
            const auto open = ops[--top];
            if (marker == Subscript) reduce_op({open.token, Index, 0}, nodes, values, count);
        } else {
            const Op op = binary_op(spelling, i);
            if (op.precedence == 0 || (op.kind == Times && i + 1 < end && records[i + 1].kind == String))
                return 0;
            while (top && ops[top - 1].kind < Group &&
                   (ops[top - 1].precedence > op.precedence ||
                    (ops[top - 1].precedence == op.precedence && op.precedence != 11)))
                reduce_op(ops[--top], nodes, values, count);
            ops[top++] = op;
            operand = true;
        }
    }
    if (operand) return 0;
    while (top) {
        const auto op = ops[--top];
        if (op.kind >= Group) return 0;
        reduce_op(op, nodes, values, count);
    }
    return count == 1 ? values[0] : 0;
}

void plan_line(device const uchar* source, device const Record* records,
               device Node* nodes, uint line) {
    nodes[line] = {NoTree, 0, 0};
    const uint count = records[line].length;
    if (count == 0 || count > MaxTokens || records[line + count].kind > Symbol) return;
    uint first = line + 1;
    uint end = first + count;
    // Only take a suffix that ends at a statement delimiter or physical EOL.
    const ulong last = token_key(source, records[end - 1]);
    if (last == key(":") || last == key(".") || last == key(";")) --end;
    const ulong prefix = token_key(source, records[first]);
    if (prefix == key("let") || prefix == key("set") ||
        prefix == key("add") || prefix == key("remove")) {
        for (uint i = first + 1; i < end; ++i) {
            const ulong separator = token_key(source, records[i]);
            if (separator == key("be") || separator == key("to") || separator == key("from")) {
                first = i + 1;
                break;
            }
        }
    } else if (prefix == key("say") || prefix == key("show") ||
               prefix == key("print") || prefix == key("return") ||
               prefix == key("while") || prefix == key("if") ||
               prefix == key("switch")) {
        ++first;
    } else if (prefix == key("else") && first + 1 < end &&
               token_key(source, records[first + 1]) == key("if")) {
        first += 2;
    }
    if (first >= end) return;
    const uint root = expression_tree(source, records, nodes, first, end);
    if (root) nodes[line] = {root, first, end};
}

kernel void plan_expressions(device const ChunkHeader* header [[buffer(0)]],
                             device const Record* records [[buffer(1)]],
                             device Node* nodes [[buffer(2)]],
                             device const uchar* source [[buffer(3)]],
                             uint tid [[thread_position_in_grid]]) {
    uint i = header->begin + tid * header->stride;
    const uint end = i + min(header->stride, header->end - i);
    while (i < end) {
        if (i == 0 || source[i - 1] == '\n') {
            plan_line(source, records, nodes, i);
            i = records[i].offset;
        } else {
            ++i;
        }
    }
}
)metal";

struct LexerBuffers {
    id<MTLBuffer> input;
    id<MTLBuffer> records;
    id<MTLBuffer> decoded;
    id<MTLBuffer> nodes;
    size_t capacity = 0;

    LexerBuffers() = default;

    LexerBuffers(id<MTLDevice> device, size_t bytes)
        : input([device newBufferWithLength:source_offset + bytes options:MTLResourceStorageModeShared]),
          records([device newBufferWithLength:(bytes + 1) * sizeof(LexRecord) options:MTLResourceStorageModeShared]),
          decoded([device newBufferWithLength:bytes options:MTLResourceStorageModeShared]),
          nodes([device newBufferWithLength:(bytes + 1) * sizeof(NodeRecord) options:MTLResourceStorageModeShared]),
          capacity(bytes) {
        if (!input || !records || !decoded || !nodes)
            throw std::runtime_error("Metal lexer buffer allocation failed");
    }

    char* source() const { return static_cast<char*>(input.contents) + source_offset; }
};

struct MetalLexer {
    id<MTLDevice> device = MTLCreateSystemDefaultDevice();
    id<MTLComputePipelineState> pipeline;
    id<MTLComputePipelineState> expression_pipeline;
    id<MTLCommandQueue> queue;
    std::mutex buffer_lock;
    LexerBuffers cached_buffers;

    MetalLexer() {
        if (!device) throw std::runtime_error("Metal device unavailable");
        NSError* error = nil;
        id<MTLLibrary> library = [device newLibraryWithSource:lexer_source options:nil error:&error];
        if (!library) throw std::runtime_error(std::string("Metal shader compilation failed: ") + error.localizedDescription.UTF8String);
        id<MTLFunction> function = [library newFunctionWithName:@"lex_source"];
        if (!function) throw std::runtime_error("Metal lexer kernel unavailable");
        pipeline = [device newComputePipelineStateWithFunction:function error:&error];
        if (!pipeline) throw std::runtime_error(std::string("Metal pipeline creation failed: ") + error.localizedDescription.UTF8String);
        function = [library newFunctionWithName:@"plan_expressions"];
        if (!function) throw std::runtime_error("Metal expression kernel unavailable");
        expression_pipeline = [device newComputePipelineStateWithFunction:function error:&error];
        if (!expression_pipeline) throw std::runtime_error(std::string("Metal expression pipeline creation failed: ") + error.localizedDescription.UTF8String);
        queue = [device newCommandQueue];
        if (!queue) throw std::runtime_error("Metal command queue unavailable");
    }
    LexerBuffers acquire_buffers(size_t bytes) {
        const size_t max_records = device.maxBufferLength / sizeof(LexRecord);
        if (bytes >= std::numeric_limits<uint32_t>::max() || bytes + 1 > max_records)
            throw std::runtime_error("source is too large for the Metal parser");

        const auto limit = std::min(cache_limit, max_records - 1);
        if (bytes > limit) return LexerBuffers(device, bytes);

        LexerBuffers available;
        {
            std::lock_guard lock(buffer_lock);
            available = std::exchange(cached_buffers, {});
        }
        if (available.capacity >= bytes) return available;
        const auto growth = std::max<size_t>(4096, available.capacity * 2);
        return LexerBuffers(device, std::max(bytes, std::min(growth, limit)));
    }

    void recycle_buffers(LexerBuffers buffers) {
        if (buffers.capacity == 0 || buffers.capacity > cache_limit) return;
        // Swap so any discarded allocation is released outside the lock.
        std::lock_guard lock(buffer_lock);
        if (buffers.capacity > cached_buffers.capacity) std::swap(buffers, cached_buffers);
    }
};

std::unique_ptr<Expr> read_expression(const NodeRecord* nodes, uint32_t index,
                                      const std::vector<Token>& tokens, size_t token_base,
                                      uint32_t record_base) {
    const auto& node = nodes[index];
    const auto& token = tokens[token_base + (index - record_base)];
    constexpr Expr::Kind kinds[] = {
        Expr::Kind::Name, Expr::Kind::Number, Expr::Kind::String, Expr::Kind::Name,
        Expr::Kind::Boolean, Expr::Kind::Nothing, Expr::Kind::Unary, Expr::Kind::Binary,
        Expr::Kind::Binary, Expr::Kind::Binary, Expr::Kind::Binary, Expr::Kind::Index, Expr::Kind::List
    };
    auto tree = std::make_unique<Expr>();
    tree->kind = kinds[node.kind];
    tree->location = token.loc;
    tree->value = token.text;
    if (node.kind == Plus) tree->value = "+";
    if (node.kind == Minus) tree->value = "-";
    if (node.kind == Times) tree->value = "*";
    if (tree->kind == Expr::Kind::Binary || tree->kind == Expr::Kind::Index)
        tree->children.push_back(read_expression(nodes, node.left, tokens, token_base, record_base));
    if (tree->kind == Expr::Kind::Unary || tree->kind == Expr::Kind::Binary || tree->kind == Expr::Kind::Index)
        tree->children.push_back(read_expression(nodes, node.right, tokens, token_base, record_base));
    return tree;
}

struct PreparedSource {
    std::vector<Token> tokens;
    std::vector<PreparedExpression> expressions;
};

struct ChunkResult {
    PreparedSource source;
    std::exception_ptr error;
};

struct ParseJob {
    std::shared_ptr<MetalLexer> lexer;
    LexerBuffers buffers;
    std::promise<Program> result;
    std::vector<ChunkResult> chunks;
    std::atomic<size_t> remaining{0};

    explicit ParseJob(std::shared_ptr<MetalLexer> owner) : lexer(std::move(owner)) {}

    ~ParseJob() { release_buffers(); }

    void release_buffers() { lexer->recycle_buffers(std::exchange(buffers, {})); }
};

PreparedSource read_tokens(std::string_view source, const LexRecord* records,
                           const char* decoded, const NodeRecord* nodes, Chunk chunk) {
    PreparedSource result;
    auto& tokens = result.tokens;
    constexpr Token::Kind kinds[] = {Token::Word, Token::Number, Token::String, Token::Symbol};
    size_t line = chunk.first_line;
    size_t column = 1;
    for (size_t offset = chunk.begin; offset < chunk.end;) {
        const auto& header = records[offset];
        const auto token_base = tokens.size();
        for (uint32_t i = 0; i < header.length; ++i) {
            const auto& token = records[offset + 1 + i];
            const Location location{line, token.column};
            if (token.kind == BadEscape) throw Error(location, "unsupported string escape");
            if (token.kind == UnterminatedString) throw Error(location, "unterminated string");
            const char* bytes = token.kind == String ? decoded : source.data();
            tokens.push_back({std::string(bytes + token.offset, token.length), location, kinds[token.kind]});
        }
        const auto& plan = nodes[offset];
        if (plan.kind != NoTree) {
            const auto record_base = static_cast<uint32_t>(offset + 1);
            result.expressions.push_back({
                token_base + (plan.left - record_base), token_base + (plan.right - record_base),
                read_expression(nodes, plan.kind, tokens, token_base, record_base)
            });
        }
        offset = header.offset;
        column = header.column;
        if (source[offset - 1] == '\n') {
            tokens.push_back({"\n", {line, column}, Token::Symbol});
            ++line;
            column = 1;
        }
    }
    if (chunk.end == source.size()) tokens.push_back({"", {line, column}, Token::End});
    return result;
}

std::vector<Chunk> split_source(std::string_view source) {
    const size_t target = std::max(target_chunk_bytes, (source.size() + max_chunks - 1) / max_chunks);
    std::vector<Chunk> chunks;
    size_t start = 0;
    size_t first_line = 1;
    while (source.size() - start >= 2 * target) {
        size_t next = start;
        size_t next_line = first_line;
        // Only split on LF, since comments and strings cannot cross a newline.
        while (next - start < target) {
            const auto* newline = static_cast<const char*>(
                std::memchr(source.data() + next, '\n', source.size() - next));
            if (!newline) break;
            next = static_cast<size_t>(newline - source.data()) + 1;
            ++next_line;
        }
        if (next - start < target || next == source.size()) break;
        chunks.push_back({start, next, first_line});
        start = next;
        first_line = next_line;
    }
    chunks.push_back({start, source.size(), first_line});
    return chunks;
}

PreparedSource join_chunks(std::vector<ChunkResult>& chunks) {
    // Report the first lexical error in source order, even if CPU workers
    // prepared the chunks in a different order.
    size_t tokens = 0;
    size_t expressions = 0;
    for (const auto& chunk : chunks) {
        if (chunk.error) std::rethrow_exception(chunk.error);
        tokens += chunk.source.tokens.size();
        expressions += chunk.source.expressions.size();
    }
    auto joined = std::move(chunks.front().source);
    if (chunks.size() == 1) return joined;
    joined.tokens.reserve(tokens);
    joined.expressions.reserve(expressions);
    for (size_t i = 1; i < chunks.size(); ++i) {
        auto& part = chunks[i].source;
        const size_t base = joined.tokens.size();
        for (auto& token : part.tokens) joined.tokens.push_back(std::move(token));
        for (auto& expression : part.expressions) {
            expression.first += base;
            expression.end += base;
            joined.expressions.push_back(std::move(expression));
        }
        part = {};
    }
    return joined;
}

void complete_chunk(const std::shared_ptr<ParseJob>& job, size_t index, Chunk chunk,
                    size_t total_bytes, bool success) {
    auto& result = job->chunks[index];
    try {
        if (!success) throw std::runtime_error("Metal parser command failed");
        const auto& shared = job->buffers;
        result.source = read_tokens({shared.source(), total_bytes},
            static_cast<const LexRecord*>(shared.records.contents),
            static_cast<const char*>(shared.decoded.contents),
            static_cast<const NodeRecord*>(shared.nodes.contents), chunk);
    } catch (...) {
        result.error = std::current_exception();
    }

    // The last worker sees all completed chunks and can return the shared buffers.
    if (job->remaining.fetch_sub(1, std::memory_order_acq_rel) != 1) return;
    job->release_buffers();
    try {
        auto prepared = join_chunks(job->chunks);
        job->result.set_value(parse_tokens(std::move(prepared.tokens), std::move(prepared.expressions)));
    } catch (...) {
        job->result.set_exception(std::current_exception());
    }
}

void encode_pass(id<MTLCommandBuffer> command, id<MTLComputePipelineState> pipeline,
                 const LexerBuffers& buffers, id<MTLBuffer> output,
                 size_t header_offset, size_t threads) {
    id<MTLComputeCommandEncoder> encoder = [command computeCommandEncoder];
    if (!encoder) throw std::runtime_error("Metal parser encoder creation failed");
    [encoder setComputePipelineState:pipeline];
    [encoder setBuffer:buffers.input offset:header_offset atIndex:0];
    [encoder setBuffer:buffers.records offset:0 atIndex:1];
    [encoder setBuffer:output offset:0 atIndex:2];
    [encoder setBuffer:buffers.input offset:source_offset atIndex:3];
    [encoder dispatchThreads:MTLSizeMake(threads, 1, 1)
        threadsPerThreadgroup:MTLSizeMake(pipeline.threadExecutionWidth, 1, 1)];
    [encoder endEncoding];
}

void submit(size_t bytes, const MetalSourceWriter& write_source, const std::shared_ptr<ParseJob>& job) {
    auto& lexer = *job->lexer;
    job->buffers = lexer.acquire_buffers(bytes);
    auto& buffers = job->buffers;
    write_source(buffers.source(), bytes);

    const auto chunks = split_source({buffers.source(), bytes});
    job->chunks.resize(chunks.size());
    job->remaining.store(chunks.size(), std::memory_order_relaxed);
    std::vector<id<MTLCommandBuffer>> commands;
    commands.reserve(chunks.size());
    for (size_t i = 0; i < chunks.size(); ++i) {
        const Chunk chunk = chunks[i];
        const size_t header_offset = i * header_stride;
        const ChunkHeader header{static_cast<uint32_t>(chunk.begin), static_cast<uint32_t>(chunk.end),
                                 bytes_per_thread};
        std::memcpy(static_cast<char*>(buffers.input.contents) + header_offset, &header, sizeof(header));

        id<MTLCommandBuffer> command = [lexer.queue commandBuffer];
        if (!command) throw std::runtime_error("Metal parser command creation failed");
        const auto threads = (chunk.end - chunk.begin + bytes_per_thread - 1) / bytes_per_thread;
        encode_pass(command, lexer.pipeline, buffers, buffers.decoded, header_offset, threads);
        encode_pass(command, lexer.expression_pipeline, buffers, buffers.nodes, header_offset, threads);

        // Each command writes a disjoint range of the shared buffers. Its
        // completion lets a CPU worker consume that range while the next runs.
        auto pending = job;
        [command addCompletedHandler:^(id<MTLCommandBuffer> completed) {
            const bool success = completed.status == MTLCommandBufferStatusCompleted;
            dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
                complete_chunk(pending, i, chunk, bytes, success);
            });
        }];
        commands.push_back(command);
    }
    for (auto command : commands) [command commit];
}
}

std::future<Program> parse_metal_async(size_t bytes, const MetalSourceWriter& write_source) {
    @autoreleasepool {
        if (bytes == 0) {
            std::promise<Program> empty;
            auto result = empty.get_future();
            empty.set_value(Program{});
            return result;
        }

        static const auto lexer = std::make_shared<MetalLexer>();
        auto job = std::make_shared<ParseJob>(lexer);
        auto result = job->result.get_future();
        submit(bytes, write_source, job);
        return result;
    }
}

std::future<Program> parse_metal_async(const std::string& source) {
    return parse_metal_async(source.size(), [&](char* shared, size_t bytes) {
        std::memcpy(shared, source.data(), bytes);
    });
}

Program parse_metal(const std::string& source) {
    return parse_metal_async(source).get();
}
}
