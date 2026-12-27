subinclude("//build_defs:oci")

# One script with two executable modes: 0555, which Please gives a binary rule's
# output, and 0755, as an action sets it. The layer declares its mode, so both
# give one layer. Flat output names: a remote executor does not create an
# output's parent directory before the command runs.
genrule(
    name = "hi_0555",
    outs = ["hi_0555"],
    cmd = "printf '#!/bin/sh\\necho hi\\n' > $OUT && chmod 0555 $OUT",
)

genrule(
    name = "hi_0755",
    outs = ["hi_0755"],
    cmd = "printf '#!/bin/sh\\necho hi\\n' > $OUT && chmod 0755 $OUT",
)

oci_layer(
    name = "from_0555",
    files = {
        "/bin/hi": ":hi_0555",
        "/etc/greeting": "greeting",
    },
    modes = {"/bin/hi": "0755"},
)

oci_layer(
    name = "from_0755",
    files = {
        "/bin/hi": ":hi_0755",
        "/etc/greeting": "greeting",
    },
    modes = {"/bin/hi": "0755"},
)

# The rule gives the same identity as the library's golden test
# (tools/oci_tool/layer/layer_test.go), whichever mode its input has, locally and on
# remote execution alike.
gentest(
    name = "layer_test",
    data = {
        "from_0555": [":from_0555|meta"],
        "from_0755": [":from_0755|meta"],
        "golden": ["golden.layer.json"],
    },
    no_test_output = True,
    test_cmd = "diff $DATA_GOLDEN $DATA_FROM_0755 && diff $DATA_GOLDEN $DATA_FROM_0555",
)
