{
  pkgs,
  lib,
  ...
}: let
  inherit
    (lib)
    mkOptionType
    mkOption
    types
    filterAttrs
    isType
    removePrefix
    assertMsg
    generators
    literalExpression
    xor
    ;

  nixtest-lib = import ./default.nix {inherit pkgs lib;};

  unsetType = mkOptionType {
    name = "unset";
    description = "unset";
    descriptionClass = "noun";
    check = value: true;
  };
  unset = {
    _type = "unset";
  };
  isUnset = isType "unset";
  unsetOr = typ:
    (types.either unsetType typ)
    // {
      inherit (typ) description getSubOptions;
    };
  mkUnsetOption = opts:
    mkOption (opts
      // {
        type = unsetOr opts.type;
        default = opts.default or unset;
        defaultText = literalExpression "unset";
      });

  filterUnset = value:
    if builtins.isAttrs value && !builtins.hasAttr "_type" value
    then let
      filteredAttrs = builtins.mapAttrs (n: v: filterUnset v) value;
    in
      filterAttrs (name: value: (!isUnset value)) filteredAttrs
    else if builtins.isList value
    then builtins.filter (elem: !isUnset elem) (map filterUnset value)
    else value;

  testsSubmodule = {
    config,
    testsBase,
    pos,
    ...
  }: {
    options = {
      pos = mkUnsetOption {
        type = types.attrs;
        description = ''
          Position of test, use `__curPos` for automatic insertion of current position.
        '';
        default = pos;
        apply = val:
          if isUnset val
          then val
          else let
            fileRelative = removePrefix testsBase val.file;
          in "${fileRelative}:${toString val.line}";
      };
      type = mkOption {
        type = types.enum ["unit" "snapshot" "script" "assertions" "vm"];
        description = ''
          Type of test, has to be one of "unit", "snapshot", "script", "assertions", or "vm".
        '';
        default = "unit";
        apply = value:
          assert assertMsg (value == "script" -> !isUnset config.script)
          "test '${config.name}' as type 'script' requires 'script' to be set";
          assert assertMsg (value == "unit" -> !isUnset config.expected)
          "test '${config.name}' as type 'unit' requires 'expected' to be set";
          assert assertMsg (value == "unit" -> (xor (isUnset config.actual) (isUnset config.actualDrv)))
          "test '${config.name}' as type 'unit' requires only 'actual' OR 'actualDrv' to be set";
          assert assertMsg (value == "assertions" -> !isUnset config.assertions)
          "test '${config.name}' as type 'assertions' requires 'assertions' to be set"; value;
      };
      name = mkOption {
        type = types.str;
        description = ''
          Name of this test.
        '';
      };
      description = mkUnsetOption {
        type = types.str;
        description = ''
          Short description of the test.
        '';
      };
      format = mkOption {
        type = types.enum ["json" "pretty"];
        description = ''
          Which format to use for serializing arbitrary values.
          Required since this config is serialized to JSON for passing it to Nixtest, so no Nix-values can be used directly.

          - `json`: serializes the data to json using `builtins.toJSON`
          - `pretty`: serializes the data to a "pretty" format using `lib.generators.toPretty`
        '';
        default = "json";
      };
      expected = mkUnsetOption {
        type = types.anything;
        description = ''
          Expected value of the test. Remember, the values are serialized (see [here](#suitesnametestsformat)).
        '';
        apply = val:
          if isUnset val || config.format == "json"
          then val
          else generators.toPretty {} val;
      };
      actual = mkUnsetOption {
        type = types.anything;
        description = ''
          Actual value of the test. Remember, the values are serialized (see [here](#suitesnametestsformat)).
        '';
        apply = val:
          if isUnset val || config.format == "json"
          then val
          else generators.toPretty {} val;
      };
      actualDrv = mkUnsetOption {
        type = types.package;
        description = ''
          Actual value of the test, but as a derivation.
          Nixtest will build this derivation when running the test, then compare the contents of the
          resulting file to the [`expected`](#suitesnametestsexpected) value.
        '';
        apply = val:
        # keep unset value
          if isUnset val
          then val
          else builtins.unsafeDiscardStringContext (val.drvPath or "");
      };
      script = mkUnsetOption {
        type = types.str;
        description = ''
          Script to run for the test.
          Nixtest will run this, failing the test if it exits with a non-zero exit code.
          Use `$out` env var to write files to the test output, Nixtest will print the outpath if any
          files are written there.
        '';
        apply = val:
          if isUnset val
          then val
          else
            builtins.unsafeDiscardStringContext
            (pkgs.writeShellScript "nixtest-${config.name}" val).drvPath;
      };
      vmConfig = mkUnsetOption {
        type = types.attrs;
        description = ''
          Configuration for `pkgs.testers.nixosTest`.
          Outputs written to `$out` (e.g. via `machine.copy_from_vm` or `machine.screenshot`) are
          kept in `/tmp` and reported by Nixtest.
        '';
        example = {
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
      };
      assertions = mkUnsetOption {
        type = types.attrsOf (types.oneOf [types.bool types.str types.attrs]);
        description = ''
          Attribute set of assertions to run for this test.
          Each assertion can evaluate to:
          - boolean (`true` for pass, `false` for fail)
          - string (custom failure message)
          - matcher result attrset (e.g. from `ntlib.asserts.*`)
        '';
      };

      finalConfig = mkOption {
        internal = true;
        type = types.attrs;
      };
    };
    config = {
      finalConfig = builtins.addErrorContext "[nixtest] while processing test ${config.name}" {
        inherit (config) name expected actual actualDrv pos description;
        type =
          if config.type == "vm"
          then "script"
          else config.type;
        assertions =
          if config.type == "assertions"
          then
            assert assertMsg (!isUnset config.assertions)
            "test '${config.name}' as type 'assertions' requires 'assertions' to be set";
            assert assertMsg (builtins.isAttrs config.assertions)
            "test '${config.name}' assertions must be an attribute set";
              builtins.mapAttrs (
                assertName: assertionExpr: let
                  evalRes = builtins.tryEval assertionExpr;
                in
                  if !evalRes.success
                  then {
                    ok = false;
                    error = true;
                    message = "Nix evaluation error (expression threw or aborted)";
                  }
                  else let
                    val = evalRes.value;
                  in
                    if builtins.isBool val
                    then {
                      ok = val;
                      message =
                        if val
                        then ""
                        else "Assertion evaluated to false";
                    }
                    else if builtins.isString val
                    then {
                      ok = false;
                      message = val;
                    }
                    else if builtins.isAttrs val && (val ? ok)
                    then {
                      ok = val.ok;
                      error = val.error or false;
                      message = val.message or "";
                      expected =
                        if val ? expected
                        then
                          (
                            if builtins.isString val.expected
                            then val.expected
                            else generators.toPretty {} val.expected
                          )
                        else "";
                      actual =
                        if val ? actual
                        then
                          (
                            if builtins.isString val.actual
                            then val.actual
                            else generators.toPretty {} val.actual
                          )
                        else "";
                    }
                    else {
                      ok = false;
                      message = "Invalid assertion return type: expected boolean, failure message string, or matcher result";
                    }
              )
              config.assertions
          else unset;
        script =
          if config.type == "vm"
          then
            assert assertMsg ((!isUnset config.vmConfig) && (config.vmConfig ? nodes) && (config.vmConfig ? testScript))
            "test '${config.name}' as type 'vm' requires 'vmConfig' to be set and contain 'nodes' & 'testScript'"; let
              inherit
                (pkgs.testers.nixosTest (
                  {
                    name = "nixtest-vm-${config.name}";
                  }
                  // config.vmConfig
                ))
                driver
                ;
            in
              builtins.unsafeDiscardStringContext
              (pkgs.writeShellScript "nixtest-vm-${config.name}" ''
                # use different TMPDIR to prevent race conditions:
                #  vde_switch: Could not bind to socket '/tmp/vde1.ctl/ctl': Address already in use
                tmpdir=$(${pkgs.coreutils}/bin/mktemp -d)
                trap '${pkgs.coreutils}/bin/rm -rf "$tmpdir"' EXIT
                if [ -n "''${out:-}" ]; then
                  TMPDIR="$tmpdir" ${driver}/bin/nixos-test-driver -o "$out"
                else
                  TMPDIR="$tmpdir" ${driver}/bin/nixos-test-driver
                fi
              '').drvPath
          else config.script;
      };
    };
  };

  suitesSubmodule = {
    name,
    config,
    testsBase,
    ...
  }: {
    options = {
      name = mkOption {
        type = types.str;
        description = ''
          Name of the suite, uses attrset name by default.
        '';
        default = name;
        defaultText = literalExpression name;
      };
      pos = mkUnsetOption {
        type = types.attrs;
        description = ''
          Position for tests, use `__curPos` for automatic insertion of current position.
          This will set `pos` for every test of this suite, useful if the suite's tests are all in a single file.
        '';
        example = literalExpression "__curPos";
      };
      tests = mkOption {
        type = types.listOf (types.submoduleWith {
          modules = [testsSubmodule];
          specialArgs = {
            inherit (config) pos;
            inherit testsBase;
          };
        });
        description = ''
          Define tests of this suite here.
        '';
        default = [];
      };

      finalConfig = mkOption {
        internal = true;
        type = types.attrs;
      };
    };
    config = {
      finalConfig = builtins.addErrorContext "[nixtest] while processing suite ${config.name}" {
        inherit (config) name;
        tests = map (test: test.finalConfig) config.tests;
      };
    };
  };

  nixtestSubmodule = {config, ...}: {
    _file = ./module.nix;
    options = {
      base = mkOption {
        type = types.str;
        description = ''
          Base directory of the tests, will be removed from the test file path.
          This makes it possible to show the relative path from the git repo, instead of ugly Nix store paths.
        '';
        default = "";
      };
      skip = mkOption {
        type = types.str;
        description = ''
          Tests to skip, is passed to Nixtest's `--skip` param.
        '';
        default = "";
      };
      suites = mkOption {
        type = types.attrsOf (types.submoduleWith {
          modules = [suitesSubmodule];
          specialArgs = {
            testsBase = config.base;
          };
        });
        description = ''
          Define your test suites here, every test belongs to a suite.
        '';
        default = {};
        example = {
          "Suite A".tests = [
            {
              name = "Some Test";
            }
          ];
        };
      };

      finalConfig = mkOption {
        internal = true;
        type = types.listOf types.attrs;
      };
      finalConfigJson = mkOption {
        internal = true;
        type = types.package;
      };
      app = mkOption {
        internal = true;
        type = types.package;
      };
    };
    config = {
      finalConfig = map (suite: filterUnset suite.finalConfig) (builtins.attrValues config.suites);
      finalConfigJson =
        builtins.addErrorContext "[nixtest] while exporting suites"
        (nixtest-lib.exportSuites config.finalConfig);
      app =
        (nixtest-lib.mkBinary {
          nixtests = config.finalConfigJson;
          extraParams = ''--skip="${config.skip}"'';
        })
        // {
          rawTests = config.finalConfig;
        };
    };
  };
in
  nixtestSubmodule
