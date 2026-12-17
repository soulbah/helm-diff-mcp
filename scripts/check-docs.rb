require "yaml"

Dir.glob("{README.md,CONTRIBUTING.md,SECURITY.md,docs/**/*.md}").each do |path|
  text = File.binread(path).force_encoding(Encoding::UTF_8)
  abort "Invalid UTF-8 in #{path}" unless text.valid_encoding?
end

Dir.glob(".github/ISSUE_TEMPLATE/*.{yml,yaml}").each do |path|
  document = YAML.safe_load(File.read(path))
  abort "Invalid issue template: #{path}" unless document.is_a?(Hash)
  if File.basename(path).match?(/\Aconfig\.ya?ml\z/)
    abort "Invalid issue template configuration: #{path}" unless document["blank_issues_enabled"] == false &&
      (!document.key?("contact_links") || document["contact_links"].is_a?(Array))
  else
    abort "Invalid issue form: #{path}" unless document["name"].is_a?(String) &&
      document["description"].is_a?(String) && document["body"].is_a?(Array) &&
      !document["body"].empty?
  end
end
