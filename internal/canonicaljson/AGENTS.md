# internal/canonicaljson/
> L2 | Parent: ../../AGENTS.md

指纹输入的规范化边界。调用方先选择字段和域。

canonicaljson.go: 递归排序对象键，保留数组顺序，拒绝不支持的值。
canonicaljson_test.go: 用合成对象验证顺序、转义和指纹域隔离。

[PROTOCOL]: Update this header on change, then check AGENTS.md
