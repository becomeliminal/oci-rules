subinclude("//build_defs:oci")

# A rule whose output is a directory, as an unpacked toolkit is: a read-only
# executable, a group-writable file, a symlink, an empty directory, and what the
# layer leaves out: a static library and lib64.
genrule(
    name = "toolkit",
    outs = ["toolkit"],
    cmd = " && ".join([
        "mkdir -p $OUT/bin $OUT/lib $OUT/lib64 $OUT/empty",
        "printf '#!/bin/sh\\n' > $OUT/bin/cc && chmod 0555 $OUT/bin/cc",
        "ln -s cc $OUT/bin/gcc",
        "printf 'shared\\n' > $OUT/lib/libc.so && chmod 0664 $OUT/lib/libc.so",
        "printf 'static\\n' > $OUT/lib/libc_static.a",
        "printf 'other\\n' > $OUT/lib64/libc.so",
    ]),
    test_only = True,
)

oci_layer(
    name = "layer",
    dirs = {"/usr/local/toolkit": ":toolkit"},
    exclude = [
        "/usr/local/toolkit/lib64",
        "*_static.a",
    ],
    owners = {"/usr/local/toolkit": {
        "uid": 65532,
        "gid": 65532,
    }},
    test_only = True,
)

oci_image(
    name = "image",
    layers = [":layer"],
    platform = "linux/amd64",
    test_only = True,
)

# Each file has the layer's own mode, whatever the directory's rule set, and
# the one owner; the image directory itself is a parent like any other.
oci_test(
    name = "dirs_structure_test",
    configs = ["dirs_test.yaml"],
    image = ":image",
    owners = {
        "/usr/local/toolkit": {
            "uid": 0,
            "gid": 0,
        },
        "/usr/local/toolkit/bin": {
            "uid": 65532,
            "gid": 65532,
        },
        "/usr/local/toolkit/bin/cc": {
            "uid": 65532,
            "gid": 65532,
        },
        "/usr/local/toolkit/bin/gcc": {
            "uid": 65532,
            "gid": 65532,
        },
    },
)

# The layer holds exactly what it should, and is the same bytes on any host:
# its digest is pinned.
#
# Regenerate with:
#   plz build //test/dirs:layer && \
#     cp plz-out/gen/test/dirs/layer.layer.json test/dirs/golden.layer.json
gentest(
    name = "dirs_test",
    data = {
        "blob": [":layer|blob"],
        "golden": ["golden.layer.json"],
        "listing": ["golden.listing"],
        "meta": [":layer|meta"],
    },
    no_test_output = True,
    test_cmd = " && ".join([
        "tar -tzf $DATA_BLOB > listing",
        "diff $DATA_LISTING listing",
        "diff $DATA_GOLDEN $DATA_META",
        "mkdir root && tar -xzf $DATA_BLOB -C root",
        "test \"$(readlink root/usr/local/toolkit/bin/gcc)\" = cc",
    ]),
)
