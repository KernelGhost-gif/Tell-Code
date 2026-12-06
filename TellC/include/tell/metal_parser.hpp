#pragma once
#include "tell/parser.hpp"
#include <functional>
#include <future>

namespace tell {
// Fills a shared Metal buffer during submission. The pointer is valid only
// during the call. The writer is skipped for empty input.
using MetalSourceWriter = std::function<void(char*, size_t)>;

// Submit GPU parsing work and return without waiting for it. The future
// contains the AST or rethrows an execution or parse error. Preparing the
// submission (including first-use setup and the source writer) can throw.
std::future<Program> parse_metal_async(size_t bytes, const MetalSourceWriter& write_source);
std::future<Program> parse_metal_async(const std::string& source);

// Synchronous convenience wrapper for callers that need the AST immediately.
Program parse_metal(const std::string& source);
}
