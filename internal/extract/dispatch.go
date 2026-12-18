package extract

import "github.com/anthropics/cx/internal/parser"

// WithNodes uses the same extractor for scans and checks of staged content.
func WithNodes(result *parser.ParseResult, basePath string) ([]EntityWithNode, error) {
	switch result.Language {
	case parser.Go:
		extractor := NewExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Python:
		extractor := NewPythonExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.TypeScript, parser.JavaScript:
		extractor := NewTypeScriptExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Rust:
		extractor := NewRustExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Java:
		extractor := NewJavaExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.C:
		extractor := NewCExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.CSharp:
		extractor := NewCSharpExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.PHP:
		extractor := NewPHPExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Cpp:
		extractor := NewCppExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Kotlin:
		extractor := NewKotlinExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	case parser.Ruby:
		extractor := NewRubyExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	default:
		// Fall back to Go extractor for unsupported languages
		extractor := NewExtractorWithBase(result, basePath)
		return extractor.ExtractAllWithNodes()
	}
}
