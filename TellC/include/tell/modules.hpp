#pragma once
#include "tell/parser.hpp"
#include <string>

namespace tell {
Program resolve_imports(Program program, const std::string& source_path);
}
