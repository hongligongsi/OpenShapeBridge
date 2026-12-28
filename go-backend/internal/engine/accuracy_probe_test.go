package engine

import (
	"fmt"
	"math"
	"testing"
)

// 仅用于本次准确率调优的临时探针测试；调优完成后删除或并入正式回归测试。
func TestAccuracyProbe(t *testing.T) {
	base := cubeTriangles(10)
	diag := 10 * math.Sqrt(3)
	tol := diag * 5e-7

	// 1) 模拟 CAD 导出 float32 噪声：每个顶点按 ±0.45 tol 扰动，跨量化格边界。
	noisy := append([]float64(nil), base...)
	for i := 0; i < len(noisy); i += 3 {
		sign := 1.0
		if (i/3)%2 == 0 {
			sign = -1
		}
		// 同一个几何点在两个面里给略有不同的扰动，模拟导出误差。
		noisy[i] += sign * tol * 0.45
		noisy[i+1] -= sign * tol * 0.4
		noisy[i+2] += sign * tol * 0.35
	}
	topo, err := BuildMeshTopology(noisy)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("PROBE noisy: closed=%v stats=%+v\n", topo.Closed, topo.Stats)

	// 2) 单个三角面绕序翻反（常见导出错误）
	flipped := append([]float64(nil), base...)
	flipped[0], flipped[3] = flipped[3], flipped[0]
	flipped[1], flipped[4] = flipped[4], flipped[1]
	flipped[2], flipped[5] = flipped[5], flipped[2]
	topo2, _ := BuildMeshTopology(flipped)
	fmt.Printf("PROBE flipped1: closed=%v stats=%+v\n", topo2.Closed, topo2.Stats)

	// 3) 整体朝内：检查有符号体积
	inward := append([]float64(nil), base...)
	for i := 0; i < len(inward); i += 9 {
		inward[i+3], inward[i+6] = inward[i+6], inward[i+3]
		inward[i+4], inward[i+7] = inward[i+7], inward[i+4]
		inward[i+5], inward[i+8] = inward[i+8], inward[i+5]
	}
	topo3, _ := BuildMeshTopology(inward)
	fmt.Printf("PROBE inward: closed=%v volume=%.3f\n", topo3.Closed, signedVolume(topo3))

	// 4) 细长零面积三角面
	sliver := append([]float64(nil), base...)
	sliver = append(sliver, 0, 0, 0, tol*0.02, 0, 0, tol*0.04, 0, 0)
	topo4, _ := BuildMeshTopology(sliver)
	fmt.Printf("PROBE sliver: closed=%v stats=%+v\n", topo4.Closed, topo4.Stats)
}
