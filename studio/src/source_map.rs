/// Convert a one-based Unicode code-point column into a zero-based LSP UTF-16 column.
pub fn codepoint_column_to_utf16(line: &str, codepoint_column: usize) -> usize {
    line.chars()
        .take(codepoint_column.saturating_sub(1))
        .map(char::len_utf16)
        .sum()
}

/// Convert a zero-based LSP UTF-16 column into a UTF-8 byte offset.
/// A position in the middle of a surrogate pair is clamped to the character start.
pub fn utf16_column_to_byte_offset(line: &str, utf16_column: usize) -> usize {
    let mut units = 0;
    for (offset, character) in line.char_indices() {
        if units == utf16_column {
            return offset;
        }
        let width = character.len_utf16();
        if units + width > utf16_column {
            return offset;
        }
        units += width;
    }
    line.len()
}

/// Convert a UTF-8 byte offset into a one-based Unicode code-point column.
pub fn byte_offset_to_codepoint_column(line: &str, byte_offset: usize) -> usize {
    let requested = byte_offset.min(line.len());
    let boundary = (0..=requested)
        .rev()
        .find(|offset| line.is_char_boundary(*offset))
        .unwrap_or(0);
    line[..boundary].chars().count() + 1
}

/// Convert a zero-based LSP UTF-16 column into a one-based code-point column.
pub fn utf16_column_to_codepoint_column(line: &str, utf16_column: usize) -> usize {
    let byte_offset = utf16_column_to_byte_offset(line, utf16_column);
    byte_offset_to_codepoint_column(line, byte_offset)
}

/// Convert a one-based Unicode code-point column into a UTF-8 byte offset.
pub fn codepoint_column_to_byte_offset(line: &str, codepoint_column: usize) -> usize {
    line.char_indices()
        .nth(codepoint_column.saturating_sub(1))
        .map(|(offset, _)| offset)
        .unwrap_or(line.len())
}

#[cfg(test)]
mod tests {
    use super::{
        byte_offset_to_codepoint_column, codepoint_column_to_byte_offset,
        codepoint_column_to_utf16, utf16_column_to_byte_offset,
        utf16_column_to_codepoint_column,
    };

    #[test]
    fn maps_unicode_columns_without_byte_or_surrogate_drift() {
        let line = "a猫🙂z";
        assert_eq!(byte_offset_to_codepoint_column(line, "a猫".len()), 3);
        assert_eq!(codepoint_column_to_byte_offset(line, 4), "a猫🙂".len());
        assert_eq!(codepoint_column_to_utf16(line, 4), 4);
        assert_eq!(utf16_column_to_byte_offset(line, 3), "a猫".len());
        assert_eq!(utf16_column_to_byte_offset(line, 4), "a猫🙂".len());
        assert_eq!(utf16_column_to_codepoint_column(line, 3), 3);
        assert_eq!(utf16_column_to_codepoint_column(line, 4), 4);
    }

    #[test]
    fn clamps_columns_beyond_the_line() {
        let line = "λ";
        assert_eq!(codepoint_column_to_utf16(line, 50), 1);
        assert_eq!(utf16_column_to_byte_offset(line, 50), line.len());
    }
}
