package main

import (
	"fmt"
	"strings"

	"github.com/dave/jennifer/jen"
)

type Node struct {
	Owner    *Node
	Children []*Node
	Name     string
	TypeName string
	Level    int
}

func generatePrefixTree(data map[string]string) *Node {
	root := &Node{
		Level: 0,
	}
	for k, v := range data {
		cur := root
		for i, c := range v {
			child := cur.findChild(string(c))
			if child == nil {
				child = &Node{
					Name:  string(c),
					Level: cur.Level + 1,
					Owner: cur,
				}
				if i == len(v)-1 {
					child.TypeName = k
				}

				cur.Children = append(cur.Children, child)
			}
			cur = child
		}
	}

	root.compatEmpty()
	root.printTree(0)

	return root
}

func (n *Node) findChild(name string) *Node {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (n *Node) printTree(indent int) {
	fmt.Printf("%s%s => %s\n", strings.Repeat(" ", indent), n.Name, n.TypeName)
	for _, c := range n.Children {
		c.printTree(indent + 2)
	}
}

func (n *Node) compatEmpty() {
	for _, c := range n.Children {
		c.compatEmpty()
	}

	if len(n.Children) == 0 && len(n.Owner.Children) == 1 {
		n.Owner.Name += n.Name
		n.Owner.TypeName = n.TypeName
		n.Owner.Children = nil
	}

	if n.Owner != nil && len(n.Owner.Children) == 1 {
		n.Owner.Name += n.Name
		n.Owner.TypeName = n.TypeName
		n.Owner.Children = n.Children
	}
}

func (n *Node) generateSearchCode(jenGroup *jen.Group, kind, source string) {
	if n.Level == 0 {
		// Root node - just return true for any identifier read
		// The actual keyword matching is done by comparing raw_keyword with constants
		jenGroup.Return(
			jen.Id("NewToken").Call(
				jen.Id(kind),
				jen.Id(RAW_VAR),
				jen.Id(SOURCE_CURSOR_VAR),
				jen.Id(CURSOR_VAR),
			),
			jen.Id(CURSOR_VAR),
			jen.Lit(true),
		)
		return
	}
}
