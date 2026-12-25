package engine

import (
	"path/filepath"
	"testing"
)

// 验证 Go 写出器生成的封闭立方体可以被 OpenCascade 独立回读为 SOLID。
func TestOcctVerifyGoWrittenSolid(t *testing.T) {
	out := filepath.Join(t.TempDir(), "cube.stp")
	res, err := WriteFacetedStep(cubeTriangles(10), out, "cube", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := OcctVerifySolid(out)
	if err != nil {
		t.Fatalf("OpenCascade 回读失败: %v", err)
	}
	if !verified.IsSolid || verified.Faces != res.Mesh.Triangles {
		t.Fatalf("OpenCascade 回读结果异常: %+v (期望 SOLID, %d 面)", verified, res.Mesh.Triangles)
	}
}

// 验证通过 CGO 链接的 OpenCascade 能读取 IGES 并写出 STEP AP214。
func TestOcctIgesToStep(t *testing.T) {
	input := filepath.Join("..", "..", "..", "public", "samples", "mounting_block.igs")
	out := filepath.Join(t.TempDir(), "block.stp")
	res, err := ConvertIGESToStep(input, out, nil)
	if err != nil {
		t.Fatalf("IGES 转换失败: %v", err)
	}
	if res.Faces < 1 || res.Bytes < 200 || len(res.SHA256) != 64 || res.Engine != "OpenCascade (CGO 原生内核)" {
		t.Fatalf("IGES 转换结果异常: %+v", res)
	}
	occt, err := OcctVerifySolid(out)
	if err != nil || occt.Faces != res.Faces {
		t.Fatalf("OpenCascade 回读 IGES 输出异常: %+v %v", occt, err)
	}
}
