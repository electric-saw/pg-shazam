package main

import (
	"fmt"
	"os"
	"path"
	"sort"

	"github.com/dave/jennifer/jen"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"gopkg.in/yaml.v3"
)

const (
	CURSOR_VAR        = "cur"
	SOURCE_CURSOR_VAR = "srcCursor"
	SOURCE_VAR        = "source"
	RAW_VAR           = "raw_keyword"
)

func searchGen(wd string) {
	if err := generateFiles(wd); err != nil {
		panic(err)
	}
}

func generateFiles(outDir string) error {

	data, err := readData(path.Join(outDir, "types.yaml"))
	if err != nil {
		return err
	}

	for kType, value := range data {
		fmt.Printf("Generating %s\n", kType)
		capType := cases.Title(language.English).String(kType)

		file := getFileHeader()
		generateFunc(file, "lex"+capType, kType, "Kind"+capType, value)

		fileName := fmt.Sprintf("gen_lex_%s.go", kType)

		fmt.Printf("Writing to file %s\n", fileName)

		outFile := path.Join(outDir, fileName)
		outWriter, err := os.OpenFile(outFile, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0664)
		if err != nil {
			return err

		}

		if err := file.Render(outWriter); err != nil {
			return err
		}

		if err := genTest(kType, value, outFile); err != nil {
			return err
		}

	}
	return nil
}

func readData(dataPath string) (map[string]map[string]string, error) {
	f, err := os.Open(dataPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data := make(map[string]map[string]string)

	err = yaml.NewDecoder(f).Decode(&data)
	return data, err
}

// generate best way to search for a token from string
func generateFunc(file *jen.File, name, goType, kind string, data map[string]string) {
	const (
		source    = "source"
		srcCursor = "srcCursor"
		cursor    = "cursor"
	)

	generateMap(file, name, goType, kind, data)

	f := file.Func().Id(name).Params(
		jen.Id(source).String(),
		jen.Id(srcCursor).Id(cursor),
	).Params(
		jen.Op("*").Id("Token"),
		jen.Id(cursor),
		jen.Bool(),
	)

	tree := generatePrefixTree(data)

	f.BlockFunc(func(g *jen.Group) {
		g.Var().Id(CURSOR_VAR).Id(cursor).Op("=").Id(srcCursor)
		genReadAllKeyword(g, kind, source)
		tree.generateSearchCode(g, kind, source)

	})
}

func generateMap(file *jen.File, name, goType, kind string, data map[string]string) {
	var keys []string
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	consts := []jen.Code{}
	for _, k := range keys {
		consts = append(consts, jen.Id(k).Op("=").Lit(data[k]))
	}

	file.Const().Defs(consts...)
}

func genReadAllKeyword(group *jen.Group, kind, source string) {
	group.Var().Id(RAW_VAR).String()

	// Skip leading whitespace
	group.Id("skipWhitespace").Op(":").For(jen.Id(CURSOR_VAR).Dot("pointer").Op("<").Id("uint").Call(jen.Id("len").Call(jen.Id(source)))).BlockFunc(func(g *jen.Group) {
		g.Id("c").Op(":=").Id(source).Index(jen.Id(CURSOR_VAR).Dot("pointer"))
		g.Switch(jen.Id("c")).BlockFunc(func(g *jen.Group) {
			// Use byte literals (numeric values) instead of rune literals
			g.Case(jen.Lit(byte(' ')), jen.Lit(byte('\t')), jen.Lit(byte('\r')), jen.Lit(byte('\n'))).BlockFunc(func(g *jen.Group) {
				g.Id(CURSOR_VAR).Dot("pointer").Op("++")
				g.Id(SOURCE_CURSOR_VAR).Dot("pointer").Op("++")
				g.If(jen.Id("c").Op("==").Lit(byte('\n'))).BlockFunc(func(g2 *jen.Group) {
					g2.Id(CURSOR_VAR).Dot("loc").Dot("Line").Op("++")
					g2.Id(CURSOR_VAR).Dot("loc").Dot("Col").Op("=").Lit(0)
					g2.Id(SOURCE_CURSOR_VAR).Dot("loc").Dot("Line").Op("++")
					g2.Id(SOURCE_CURSOR_VAR).Dot("loc").Dot("Col").Op("=").Lit(0)
				}).Else().BlockFunc(func(g2 *jen.Group) {
					g2.Id(CURSOR_VAR).Dot("loc").Dot("Col").Op("++")
					g2.Id(SOURCE_CURSOR_VAR).Dot("loc").Dot("Col").Op("++")
				})
			})
			g.Default().BlockFunc(func(g *jen.Group) {
				g.Break().Id("skipWhitespace")
			})
		})
	})

	// Check if we've reached the end
	group.If(jen.Id(CURSOR_VAR).Dot("pointer").Op(">=").Id("uint").Call(jen.Id("len").Call(jen.Id(source)))).BlockFunc(func(g *jen.Group) {
		g.Return(jen.Nil(), jen.Id(SOURCE_CURSOR_VAR), jen.Lit(false))
	})

	// Read identifier/keyword
	group.Var().Id("startCur").Op("=").Id(CURSOR_VAR)
	group.For(jen.Id(CURSOR_VAR).Dot("pointer").Op("<").Id("uint").Call(jen.Id("len").Call(jen.Id(source)))).BlockFunc(func(g *jen.Group) {
		g.Id("c").Op(":=").Id(source).Index(jen.Id(CURSOR_VAR).Dot("pointer"))
		g.Id("isAlpha").Op(":=").Parens(jen.Id("c").Op(">=").Lit(byte('a')).Op("&&").Id("c").Op("<=").Lit(byte('z'))).Op("||").Parens(jen.Id("c").Op(">=").Lit(byte('A')).Op("&&").Id("c").Op("<=").Lit(byte('Z')))
		g.Id("isDigit").Op(":=").Id("c").Op(">=").Lit(byte('0')).Op("&&").Id("c").Op("<=").Lit(byte('9'))
		g.Id("isUnderscore").Op(":=").Id("c").Op("==").Lit(byte('_'))
		g.If(jen.Op("!").Id("isAlpha").Op("&&").Op("!").Id("isDigit").Op("&&").Op("!").Id("isUnderscore")).BlockFunc(func(g2 *jen.Group) {
			g2.Break()
		})
		g.Id(CURSOR_VAR).Dot("pointer").Op("++")
		g.Id(CURSOR_VAR).Dot("loc").Dot("Col").Op("++")
	})

	// Extract the keyword text
	group.Id(RAW_VAR).Op("=").Id("source").Index(jen.Id("startCur").Dot("pointer").Op(":").Id(CURSOR_VAR).Dot("pointer"))

	// If we didn't read any characters, return false (not a keyword/identifier)
	group.If(jen.Id("len").Call(jen.Id(RAW_VAR)).Op("==").Lit(0)).BlockFunc(func(g *jen.Group) {
		g.Return(jen.Nil(), jen.Id(SOURCE_CURSOR_VAR), jen.Lit(false))
	})
}
