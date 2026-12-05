# Usage

## Flake Module

The easiest way to use Nixtest is probably using the flakeModule.
Just import `nixtest.flakeModule`, then define suites and tests in `perSystem`:

```nix
{
  inputs.nixtest.url = "gitlab:TECHNOFAB/nixtest?dir=lib";
  # ... mkFlake ...
  imports = [
    inputs.nixtest.flakeModule
  ];
  
  # perSystem
    nixtest = {
      # regex of tests to skip. Can also be passed as CLI arg
      skip = "";
      suites = {
        "Suite A" = {
          # pos shows the file the test was declared in in the summary and 
          # junit report by setting it on the suite, all tests inherit this pos
          pos = __curPos; 
          tests = [
            # define tests here (see below)
          ];
        };
        "Suite B" = {
          # etc.
        };
      };
    };
  # ...
}
```

## Library

You can also use the lib directly, like this for example:

```nix
packages.tests = ntlib.mkNixtest {
  modules = ntlib.autodiscover {dir = ./tests;};
  args = {
    inherit pkgs ntlib;
  };
};
```

This will auto-discover all test files ending with `_test.nix`.
See [reference](reference.md) for all params to `autodiscover`.

`ntlib` can be defined like this:

```nix
ntlib = inputs.nixtests.lib {inherit pkgs;};
```

## Define Tests

There are currently 3 types of tests:

- `snapshot` -> snapshot testing, only needs `actual` and compares that to the snapshot
- `unit` -> equality checking, needs `expected` and `actual` or `actualDrv`
- `script` -> shell script test, needs `script`
- `vm` -> NixOS VM test, needs `vmConfig`

Examples:

```nix
[
  {
    name = "unit-test"; # required
    type = "unit";  # default is unit
    expected = 1;
    actual = 1;
  }
  {
    name = "snapshot-test";
    type = "snapshot";
    # snapshot tests use snapshot files (stored by default in ./snapshots/)
    # and compare the "actual" value below with these files
    actual = 1;
  }
  {
    name = "snapshot-derivation-test";
    type = "snapshot";
    # instead of passing a nix expression, we can also use a derivation to do
    # more complex stuff. Will only be built when running the test (+ included
    # in the test time).
    actualDrv = pkgs.runCommand "test-snapshot" {} ''
      echo '"snapshot drv"' > $out
    '';
  }
  {
    name = "script-test";
    type = "script";
    # `$out` is also available if the script wants to keep output files in `/tmp`
    script = 
    # there are two modes, "default"/"pure" and "impure"
    # in impure mode all env variables etc. from your current session are kept
    # and are available to the test (using --impure).
    # to make it more reproducible and cleaner, the default is pure
    # mode which will unset all env variables before running the test. That 
    # requires you to set PATH yourself then:
    # 
    # ''
    #  export PATH="${lib.makeBinPath [pkgs.gnugrep]}"
    #  grep -q "test" ${builtins.toFile "test" "test"}
    # '';
    #
    # you can also use the helpers to make it nicer to read:
    ''
      ${ntlib.helpers.path [pkgs.gnugrep]}
      ${ntlib.helpers.scriptHelpers}  # this adds helpers like assert etc.
      assert_file_contains ${builtins.toFile "test" "test"} "test" "file should contain 'test'"
    '';
  }
  {
    name = "pretty-test";
    # by default it uses json to serialize and compare the values. Derivations
    # and functions don't really work that way though, so you can also use
    # "pretty" to use lib.generators.toPretty
    format = "pretty";
    # you can also set the pos here
    pos = __curPos;
    expected = pkgs.hello;
    actual = pkgs.hello;
  }
  {
    name = "vm-test";
    type = "vm";
    # gets passed to pkgs.testers.nixosTest, so same params apply
    # name gets automatically set, so thats not required
    # files written to `$out` (e.g. `machine.copy_from_vm`, `machine.screenshot`) are kept in `/tmp` and reported
    vmConfig = {
      nodes.machine = {
        services.nginx.enable = true;
      };
      testScript =
        # py
        ''
          machine.wait_for_unit("nginx.service")
          machine.wait_for_open_port(80)
        '';
    };
  }
{
    name = "assertions-test";
    type = "assertions";
    assertions = {
      # Use rich matchers with automatic failure details (available as ntlib.asserts.* or ntlib.expect.*):
      "equality" = ntlib.asserts.eq 200 response.status;
      "greater than" = ntlib.asserts.gt config.port 1024;
      "list contains" = ntlib.asserts.contains config.users "admin";
      "has attribute" = ntlib.asserts.hasAttr "nginx" config.services;
      "matches regex" = ntlib.asserts.matches "^v[0-9]+" pkg.version;
      "throws error" = ntlib.asserts.throws (throw "invalid config");

      # Or simple booleans:
      "is enabled" = config.enable == true;

      # Or custom failure messages:
      "memory limit" = if mem > 512 then true else "memory was ${toString mem}MB (expected > 512MB)";
    };
  }
]
```

!!! note

    for more examples see [examples](./examples.md)
