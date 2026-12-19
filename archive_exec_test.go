package main

import (
	"fmt"
	"reflect"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestDownloadExtractExecute(t *testing.T) {
	const get = "curl -o bundle.tar.gz https://example.com/bundle.tar.gz\n"
	const unpack = "tar -xzf bundle.tar.gz -C out\n"
	const execute = "./out/tool\n"
	tests := []struct {
		name, script               string
		download, extract, execute uint
	}{
		{"tar with destination", get + "mkdir -p out\n" + unpack + "chmod +x out/tool\n" + execute, 1, 3, 5},
		{"quoted variable paths", "curl -o \"$archive\" \"$url\"\ntar -xJf \"${archive}\" -C \"$dir\"\n\"${dir}/tool\"\n", 1, 2, 3},
		{"unzip before destination", "curl -o bundle.zip https://example.com/bundle.zip\nunzip -q bundle.zip -d out\nbash out/subdir/setup.sh\n", 1, 2, 3},
		{"unzip grouped flags", "curl --output bundle.zip https://example.com/bundle.zip\nunzip -oqd out bundle.zip\n" + execute, 1, 2, 3},
		{"tar long options", get + "tar --extract --directory out --file ./bundle.tar.gz\nsh ./out/tool\n", 1, 2, 3},
		{"tar separate short flags", get + "tar -C out -x -f bundle.tar.gz\n" + execute, 1, 2, 3},
		{"tar extraction in current directory", get + "tar -xf bundle.tar.gz\n./tool\n", 1, 2, 3},
		{"unzip without execution", "curl -o bundle.zip https://example.com/bundle.zip\nunzip bundle.zip\n", 0, 0, 0},
		{"unzip default and shell invocation", "curl -o bundle.zip https://example.com/bundle.zip\nunzip bundle.zip\ndash scripts/setup.sh\n", 1, 2, 3},
		{"trailing slash and nested path", get + "tar -xf bundle.tar.gz -C out/\n./out/deep/tool\n", 1, 2, 3},
		{"archive and execution inside a function", "setup() {\n  " + get + "  " + unpack + "  " + execute + "}\n", 2, 3, 4},
		{"one conditional chain", "curl -o bundle.tar.gz https://example.com/bundle.tar.gz && tar -xf bundle.tar.gz -C out && ./out/tool\n", 1, 1, 1},
		{"closest extraction directory", get + unpack + "tar -xf bundle.tar.gz -C out/inner\n./out/inner/tool\n", 1, 3, 4},
		{"preexisting archive", unpack + execute, 0, 0, 0},
		{"different archive", get + "tar -xf other.tar.gz -C out\n" + execute, 0, 0, 0},
		{"tar listing is not extraction", get + "tar -tf bundle.tar.gz -C out\n" + execute, 0, 0, 0},
		{"unzip test is not extraction", "curl -o bundle.zip https://example.com/bundle.zip\nunzip -t bundle.zip -d out\n" + execute, 0, 0, 0},
		{"target sibling with same prefix", get + unpack + "./outdated/tool\n", 0, 0, 0},
		{"target outside directory", get + unpack + "./other/tool\n", 0, 0, 0},
		{"target is the directory itself", get + unpack + "./out\n", 0, 0, 0},
		{"parent component", get + unpack + "./out/../other/tool\n", 0, 0, 0},
		{"absolute path relative to cwd default", get + "tar -xf bundle.tar.gz\n/usr/bin/true\n", 0, 0, 0},
		{"archive path from different scope", get + "extract() {\n" + unpack + execute + "}\n", 0, 0, 0},
		{"directory variable is reassigned", get + "tar -xf bundle.tar.gz -C \"$dir\"\ndir=other\n\"$dir/tool\"\n", 0, 0, 0},
		{"archive path variable is reassigned", "curl -o \"$archive\" \"$url\"\narchive=other\ntar -xf \"$archive\" -C out\n" + execute, 0, 0, 0},
		{"execution in another directory", get + unpack + "cd another\n" + execute, 0, 0, 0},
		{"chmod alone is not execution", get + unpack + "chmod +x out/tool\n", 0, 0, 0},
		{"background extraction", get + "tar -xf bundle.tar.gz -C out &\n" + execute, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scan([]byte(tt.script), syntax.LangBash)
			if err != nil {
				t.Fatal(err)
			}
			var want []finding
			if tt.download != 0 {
				want = []finding{{
					tt.execute, "download-extract-execute",
					fmt.Sprintf("executes a path under the directory used to extract an archive at line %d, downloaded by curl at line %d",
						tt.extract, tt.download),
				}}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("findings = %#v, want %#v", got, want)
			}
		})
	}
}
