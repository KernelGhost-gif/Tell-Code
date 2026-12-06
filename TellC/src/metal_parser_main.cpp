#include "tell/metal_parser.hpp"
#include <fstream>
#include <iostream>
#include <iterator>

namespace {
std::future<tell::Program> parse_file(std::ifstream& input) {
    input.seekg(0, std::ios::end);
    const auto end = input.tellg();
    if (end < 0) {
        // Streams such as /dev/stdin may not support seeking.
        input.clear();
        std::string source((std::istreambuf_iterator<char>(input)), std::istreambuf_iterator<char>());
        if (input.bad()) throw std::runtime_error("Cannot read input");
        return tell::parse_metal_async(source);
    }

    input.seekg(0, std::ios::beg);
    if (!input) throw std::runtime_error("Cannot seek input");
    return tell::parse_metal_async(static_cast<size_t>(end), [&](char* shared, size_t bytes) {
        if (!input.read(shared, static_cast<std::streamsize>(bytes)))
            throw std::runtime_error("Cannot read input");
    });
}
}

int main(int argc, char** argv) {
    if (argc != 2) {
        std::cerr << "Usage: tell-parse-metal <source.tell>\n";
        return 2;
    }
    std::ifstream input(argv[1], std::ios::binary);
    if (!input) { std::cerr << "Cannot open " << argv[1] << '\n'; return 2; }
    try {
        auto program = parse_file(input).get();
        std::cout << "Parsed " << program.statements.size() << " top-level statements\n";
    } catch (const tell::Error& error) {
        std::cerr << argv[1] << ':' << error.location.line << ':' << error.location.column << ": " << error.what() << '\n';
        return 1;
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
        return 2;
    }
}
